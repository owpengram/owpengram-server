package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"testing"

	"go.uber.org/zap"

	filesapp "telesrv/internal/app/files"
	"telesrv/internal/botapi"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// botAPIMultipartUpload is one Bot API send method called the way curl -F
// and the bot libraries call it: a multipart upload with no MIME type for
// the file (application/octet-stream) and no width/height/duration fields.
type botAPIMultipartUpload struct {
	method, field, fileName string
	data                    []byte
	// check validates the message the method answered with.
	check func(t *testing.T, message map[string]json.RawMessage)
}

func botAPIMultipartUploads(t *testing.T) []botAPIMultipartUpload {
	t.Helper()
	has := func(key string) func(*testing.T, map[string]json.RawMessage) {
		return func(t *testing.T, message map[string]json.RawMessage) {
			t.Helper()
			if _, ok := message[key]; !ok {
				t.Fatalf("message has no %q: %v", key, botAPIMessageKeys(message))
			}
		}
	}
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 24)...)
	return []botAPIMultipartUpload{
		{"sendVoice", "voice", "audio.ogg", testOggOpus(48000*3 + 312), has("voice")},
		{"sendAudio", "audio", "audio.ogg", testOggOpus(48000*5 + 312), has("audio")},
		{"sendVideo", "video", "clip.mp4", testMP4(t, 640, 360, 1000, 4000, false), has("video")},
		{"sendSticker", "sticker", "sticker.webp", webp, has("sticker")},
		// Telegram answers an animation with both "animation" and "document".
		{"sendAnimation", "animation", "clip.mp4", testMP4(t, 320, 240, 1000, 2000, false), has("animation")},
	}
}

func botAPIMessageKeys(message map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(message))
	for key := range message {
		keys = append(keys, key)
	}
	return keys
}

// startBotAPIGateway runs the real Bot API HTTP gateway in front of the
// fixture's router and returns its base URL.
func startBotAPIGateway(t *testing.T, fixture botAPIReceiveFixture) string {
	t.Helper()
	bots, ok := fixture.router.deps.Bots.(botapi.BotsService)
	if !ok {
		t.Fatal("fixture bots service is not a botapi.BotsService")
	}
	users, ok := fixture.router.deps.Users.(botapi.UsersService)
	if !ok {
		t.Fatal("fixture users service is not a botapi.UsersService")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	srv, err := botapi.Start(ctx, addr, bots, users, fixture.router, fixture.router, zap.NewNop())
	if err != nil {
		cancel()
		t.Fatalf("start bot api gateway: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
	})
	return "http://" + addr
}

// postBotAPI calls method with a multipart body (file != nil) or form fields
// and returns the "result" message, failing on ok=false.
func postBotAPI(t *testing.T, base, token, method string, fields map[string]string, field, fileName string, file []byte) map[string]json.RawMessage {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		_ = writer.WriteField(key, value)
	}
	if file != nil {
		part, err := writer.CreateFormFile(field, fileName) // application/octet-stream, like curl -F
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(file)
	}
	_ = writer.Close()
	resp, err := http.Post(base+"/bot"+token+"/"+method, writer.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var answer struct {
		OK          bool                       `json:"ok"`
		Description string                     `json:"description"`
		Result      map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatalf("%s: decode %s: %v", method, raw, err)
	}
	if !answer.OK || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: HTTP %d %s", method, resp.StatusCode, raw)
	}
	return answer.Result
}

// runBotAPIMultipartSends sends every file kind of issue #9 through the HTTP
// gateway as an upload, then again by the file_id it answered with.
func runBotAPIMultipartSends(t *testing.T, fixture botAPIReceiveFixture, uploads []botAPIMultipartUpload) {
	t.Helper()
	botAPITestStartBot(t, fixture.router, fixture.owner.ID, fixture.bot.ID)
	base := startBotAPIGateway(t, fixture)
	token := domain.FormatBotToken(fixture.bot.ID, "secret")
	chatID := itoa64(fixture.owner.ID)
	for _, upload := range uploads {
		t.Run(upload.method, func(t *testing.T) {
			sent := postBotAPI(t, base, token, upload.method, map[string]string{"chat_id": chatID}, upload.field, upload.fileName, upload.data)
			upload.check(t, sent)
			var file struct {
				FileID string `json:"file_id"`
			}
			if err := json.Unmarshal(sent[upload.field], &file); err != nil || file.FileID == "" {
				t.Fatalf("%s answered no file_id: %s", upload.field, sent[upload.field])
			}
			again := postBotAPI(t, base, token, upload.method, map[string]string{"chat_id": chatID, upload.field: file.FileID}, "", "", nil)
			upload.check(t, again)
			if owner := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID); owner.Media == nil || owner.Media.Document == nil {
				t.Fatalf("recipient copy has no document: %+v", owner.Media)
			}
		})
	}
}

// Issue #9: sendVoice/sendAudio/sendVideo/sendSticker/sendAnimation answered
// 400 MEDIA_INVALID to every multipart upload. Through the real HTTP gateway
// and router (files faked).
func TestBotAPIHTTPMultipartFileKinds(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	fixture.router.deps.Files = &fakeFiles{}
	runBotAPIMultipartSends(t, fixture, botAPIMultipartUploads(t))
}

// The same with the real files service: postgres media store and localfs
// blob storage, the setup of the issue.
func TestBotAPIHTTPMultipartFileKindsPostgresLocalFS(t *testing.T) {
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to run")
	}
	ctx := context.Background()
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	blobs, err := filesapp.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("localfs: %v", err)
	}
	fixture := newBotAPIReceiveFixture(t, false)
	fixture.router.deps.Files = filesapp.NewService(postgres.NewMediaStore(pool), blobs, 2)
	runBotAPIMultipartSends(t, fixture, botAPIMultipartUploads(t))
}
