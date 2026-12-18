package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"telesrv/internal/domain"
)

type fakeProfileGateway struct {
	fakeBotAPIGateway
	setLang      string
	setUpd       domain.BotInfoUpdate
	setCalls     int
	info         domain.BotDisplayInfo
	getLang      string
	rights       map[bool]domain.ChannelAdminRights
	photoBytes   []byte
	photoAnim    bool
	photoTS      float64
	photoRemoved bool
}

func (f *fakeProfileGateway) BotAPISetMyInfo(_ context.Context, _ int64, lang string, upd domain.BotInfoUpdate) error {
	f.setLang, f.setUpd = lang, upd
	f.setCalls++
	return nil
}

func (f *fakeProfileGateway) BotAPIGetMyInfo(_ context.Context, _ int64, lang string) (domain.BotDisplayInfo, error) {
	f.getLang = lang
	return f.info, nil
}

func (f *fakeProfileGateway) BotAPISetMyDefaultAdminRights(_ context.Context, _ int64, forChannels bool, rights domain.ChannelAdminRights) error {
	if f.rights == nil {
		f.rights = map[bool]domain.ChannelAdminRights{}
	}
	f.rights[forChannels] = rights
	return nil
}

func (f *fakeProfileGateway) BotAPIGetMyDefaultAdminRights(_ context.Context, _ int64, forChannels bool) (domain.ChannelAdminRights, error) {
	return f.rights[forChannels], nil
}

func (f *fakeProfileGateway) BotAPISetMyProfilePhoto(_ context.Context, _ int64, animated bool, data []byte, ts float64) error {
	f.photoAnim, f.photoBytes, f.photoTS = animated, data, ts
	return nil
}

func (f *fakeProfileGateway) BotAPIRemoveMyProfilePhoto(context.Context, int64) error {
	f.photoRemoved = true
	return nil
}

func TestProfileNameDescriptionMethods(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeProfileGateway{info: domain.BotDisplayInfo{Name: "Бот", About: "short", Description: "long"}}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "setMyName", `{"name":"Бот","language_code":"UK"}`)
	if rec.Code != http.StatusOK || gateway.setLang != "uk" || !gateway.setUpd.SetName || gateway.setUpd.Name != "Бот" {
		t.Fatalf("setMyName status=%d body=%s lang=%q upd=%+v", rec.Code, rec.Body.String(), gateway.setLang, gateway.setUpd)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setMyShortDescription", `{"short_description":""}`)
	if rec.Code != http.StatusOK || !gateway.setUpd.SetAbout || gateway.setUpd.About != "" || gateway.setLang != "" {
		t.Fatalf("setMyShortDescription status=%d upd=%+v", rec.Code, gateway.setUpd)
	}
	// Removing the default name is a no-op: a bot always has a name.
	calls := gateway.setCalls
	rec = performBotAPIRequest(t, h, bots.profile, "setMyName", `{}`)
	if rec.Code != http.StatusOK || gateway.setCalls != calls {
		t.Fatalf("setMyName empty status=%d calls=%d", rec.Code, gateway.setCalls)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "setMyDescription", `{"description":"x","language_code":"ukr"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad language status=%d body=%s", rec.Code, rec.Body.String())
	}
	long := bytes.Repeat([]byte("я"), 121)
	rec = performBotAPIRequest(t, h, bots.profile, "setMyShortDescription", `{"short_description":"`+string(long)+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("too long status=%d", rec.Code)
	}

	for method, want := range map[string]string{
		"getMyName":             `{"name":"Бот"}`,
		"getMyDescription":      `{"description":"long"}`,
		"getMyShortDescription": `{"short_description":"short"}`,
	} {
		rec = performBotAPIRequest(t, h, bots.profile, method, `{"language_code":"de"}`)
		var resp apiResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if rec.Code != http.StatusOK || string(resp.Result) != want || gateway.getLang != "de" {
			t.Fatalf("%s status=%d result=%s lang=%q", method, rec.Code, resp.Result, gateway.getLang)
		}
	}
}

func TestProfileDefaultAdministratorRights(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeProfileGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "setMyDefaultAdministratorRights",
		`{"rights":{"can_pin_messages":true,"can_manage_topics":true,"is_anonymous":false,"unknown":1},"for_channels":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("set status=%d body=%s", rec.Code, rec.Body.String())
	}
	got := gateway.rights[false]
	if !got.PinMessages || !got.ManageTopics || !got.ManageChat {
		t.Fatalf("stored rights = %+v (can_manage_chat is implied)", got)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getMyDefaultAdministratorRights", `{}`)
	var resp struct {
		Result map[string]bool `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Result["can_pin_messages"] || !resp.Result["can_manage_chat"] || resp.Result["is_anonymous"] {
		t.Fatalf("get result = %s", rec.Body.String())
	}
	if _, ok := resp.Result["can_post_messages"]; ok {
		t.Fatalf("group rights carry can_post_messages: %s", rec.Body.String())
	}
	rec = performBotAPIRequest(t, h, bots.profile, "getMyDefaultAdministratorRights", `{"for_channels":true}`)
	resp.Result = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if v, ok := resp.Result["can_post_messages"]; !ok || v {
		t.Fatalf("empty channel rights = %s", rec.Body.String())
	}
}

func TestProfilePhotoAndLogOut(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeProfileGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	token := domain.FormatBotToken(bots.profile.BotUserID, bots.profile.TokenSecret)

	upload := func(photo string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("photo", photo)
		part, _ := writer.CreateFormFile("pic", "a.mp4")
		_, _ = part.Write([]byte("video-bytes"))
		_ = writer.Close()
		req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/setMyProfilePhoto", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := upload(`{"type":"animated","animation":"attach://pic","main_frame_timestamp":1.5}`)
	if rec.Code != http.StatusOK || !gateway.photoAnim || string(gateway.photoBytes) != "video-bytes" || gateway.photoTS != 1.5 {
		t.Fatalf("animated status=%d body=%s anim=%v ts=%v", rec.Code, rec.Body.String(), gateway.photoAnim, gateway.photoTS)
	}
	rec = upload(`{"type":"static","photo":"AgADfileid"}`)
	if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("Bad Request: photo must be uploaded as an InputFile")) {
		t.Fatalf("file_id photo status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = upload(`{"type":"video"}`)
	if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("invalid profile photo type specified")) {
		t.Fatalf("bad type status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = performBotAPIRequest(t, h, bots.profile, "removeMyProfilePhoto", `{}`)
	if rec.Code != http.StatusOK || !gateway.photoRemoved {
		t.Fatalf("remove status=%d", rec.Code)
	}
	for _, method := range []string{"logOut", "close"} {
		rec = performBotAPIRequest(t, h, bots.profile, method, `{}`)
		if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"result":true`)) {
			t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	// A gateway without the profile surface answers 404 as before.
	plain := (&handler{bots: bots, gateway: &fakeBotAPIGateway{}}).routes()
	if rec := performBotAPIRequest(t, plain, bots.profile, "getMyName", `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("no surface status=%d", rec.Code)
	}
}
