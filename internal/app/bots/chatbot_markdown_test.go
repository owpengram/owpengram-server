package bots

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"telesrv/internal/domain"
)

type mdWant struct {
	typ  domain.MessageEntityType
	text string
	url  string
	lang string
}

func mdEntityText(t *testing.T, text string, e domain.MessageEntity) string {
	t.Helper()
	units := utf16.Encode([]rune(text))
	if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(units) {
		t.Fatalf("entity %+v out of bounds for %q (%d UTF-16 units)", e, text, len(units))
	}
	return string(utf16.Decode(units[e.Offset : e.Offset+e.Length]))
}

func checkMarkdown(t *testing.T, src string, streaming bool, wantText string, want ...mdWant) {
	t.Helper()
	text, entities := chatBotFormat(src, streaming)
	if text != wantText {
		t.Fatalf("chatBotFormat(%q, %v) text = %q, want %q", src, streaming, text, wantText)
	}
	if len(entities) != len(want) {
		t.Fatalf("chatBotFormat(%q, %v) entities = %+v, want %d entities %+v", src, streaming, entities, len(want), want)
	}
	for i, w := range want {
		e := entities[i]
		if e.Type != w.typ || mdEntityText(t, text, e) != w.text || e.URL != w.url || e.Language != w.lang {
			t.Fatalf("chatBotFormat(%q, %v) entity[%d] = %+v (%q), want %+v", src, streaming, i, e, mdEntityText(t, text, e), w)
		}
	}
}

func TestChatBotMarkdownInline(t *testing.T) {
	checkMarkdown(t, "Hello **world** and *you*", false, "Hello world and you",
		mdWant{typ: domain.MessageEntityBold, text: "world"},
		mdWant{typ: domain.MessageEntityItalic, text: "you"})
	checkMarkdown(t, "__bold__ and _italic_ and ~~old~~", false, "bold and italic and old",
		mdWant{typ: domain.MessageEntityBold, text: "bold"},
		mdWant{typ: domain.MessageEntityItalic, text: "italic"},
		mdWant{typ: domain.MessageEntityStrike, text: "old"})
	checkMarkdown(t, "Use `a*b_c` here", false, "Use a*b_c here",
		mdWant{typ: domain.MessageEntityCode, text: "a*b_c"})
	checkMarkdown(t, `\*not italic\* and \_no\_`, false, "*not italic* and _no_")
	checkMarkdown(t, "这是**重点**内容", false, "这是重点内容",
		mdWant{typ: domain.MessageEntityBold, text: "重点"})
}

func TestChatBotMarkdownLeavesWordsAndMathAlone(t *testing.T) {
	for _, src := range []string{
		"snake_case_name and my_var_2 text_here",
		"2*3*4 = 24 and a * b * c",
		"price* and _ alone and ~ tilde",
		"C:\\Users\\name\\file_v2.txt",
	} {
		text, entities := chatBotFormat(src, false)
		if text != src || len(entities) != 0 {
			t.Fatalf("chatBotFormat(%q) = %q %+v, want unchanged plain text", src, text, entities)
		}
	}
}

func TestChatBotMarkdownNested(t *testing.T) {
	checkMarkdown(t, "***both*** and **bold _it_**", false, "both and bold it",
		mdWant{typ: domain.MessageEntityBold, text: "both"},
		mdWant{typ: domain.MessageEntityItalic, text: "both"},
		mdWant{typ: domain.MessageEntityBold, text: "bold it"},
		mdWant{typ: domain.MessageEntityItalic, text: "it"})
	checkMarkdown(t, "**See [the *docs*](https://owpengram.org)**", false, "See the docs",
		mdWant{typ: domain.MessageEntityBold, text: "See the docs"},
		mdWant{typ: domain.MessageEntityTextURL, text: "the docs", url: "https://owpengram.org"},
		mdWant{typ: domain.MessageEntityItalic, text: "docs"})
}

func TestChatBotMarkdownUTF16Offsets(t *testing.T) {
	text, entities := chatBotFormat("🙂 **Привіт** 👍 _світ_", false)
	if text != "🙂 Привіт 👍 світ" {
		t.Fatalf("text = %q", text)
	}
	want := []domain.MessageEntity{
		{Type: domain.MessageEntityBold, Offset: 3, Length: 6},
		{Type: domain.MessageEntityItalic, Offset: 13, Length: 4},
	}
	if len(entities) != len(want) || entities[0] != want[0] || entities[1] != want[1] {
		t.Fatalf("entities = %+v, want %+v", entities, want)
	}
}

func TestChatBotMarkdownLinks(t *testing.T) {
	checkMarkdown(t, "See [the docs](https://owpengram.org/docs) now", false, "See the docs now",
		mdWant{typ: domain.MessageEntityTextURL, text: "the docs", url: "https://owpengram.org/docs"})
	checkMarkdown(t, "[add server](owpg://addserver?host=chat.example.com&port=2398) or [channel](tg://resolve?domain=owpengram)", false, "add server or channel",
		mdWant{typ: domain.MessageEntityTextURL, text: "add server", url: "owpg://addserver?host=chat.example.com&port=2398"},
		mdWant{typ: domain.MessageEntityTextURL, text: "channel", url: "tg://resolve?domain=owpengram"})
	checkMarkdown(t, "[Wiki](https://en.wikipedia.org/wiki/Go_(programming_language)).", false, "Wiki.",
		mdWant{typ: domain.MessageEntityTextURL, text: "Wiki", url: "https://en.wikipedia.org/wiki/Go_(programming_language)"})
	// Unsafe or relative targets never become links.
	checkMarkdown(t, "[click](javascript:alert(1))", false, "click (javascript:alert(1))")
	checkMarkdown(t, "[site](owpengram.org)", false, "site (owpengram.org)")
	checkMarkdown(t, "[https://owpengram.org](https://owpengram.org)", false, "https://owpengram.org")
	// Bare URLs stay as typed, "_" and "*" inside them are not formatting.
	checkMarkdown(t, "Visit https://example.com/a_b_c_ and **https://x.org/p_q**", false, "Visit https://example.com/a_b_c_ and https://x.org/p_q",
		mdWant{typ: domain.MessageEntityBold, text: "https://x.org/p_q"})
	checkMarkdown(t, "not a [link] and [x](no spaces allowed)", false, "not a [link] and [x](no spaces allowed)")
}

func TestChatBotMarkdownBlocks(t *testing.T) {
	src := "## Install\nRun:\n```bash\n./start.sh --name **x** _y_\n```\nDone"
	checkMarkdown(t, src, false, "Install\nRun:\n./start.sh --name **x** _y_\nDone",
		mdWant{typ: domain.MessageEntityBold, text: "Install"},
		mdWant{typ: domain.MessageEntityPre, text: "./start.sh --name **x** _y_", lang: "bash"})
	checkMarkdown(t, "- one\n* **two**\n  + three\n1. four", false, "• one\n• two\n  • three\n1. four",
		mdWant{typ: domain.MessageEntityBold, text: "two"})
	checkMarkdown(t, "> quoted **text**\n> more\nafter", false, "quoted text\nmore\nafter",
		mdWant{typ: domain.MessageEntityBlockquote, text: "quoted text\nmore"},
		mdWant{typ: domain.MessageEntityBold, text: "text"})
	checkMarkdown(t, "a\n---\nb", false, "a\n——————\nb")
	checkMarkdown(t, "# Title #\ntext", false, "Title\ntext",
		mdWant{typ: domain.MessageEntityBold, text: "Title"})
	// An unclosed fence (the model ran out of tokens) runs to the end.
	checkMarkdown(t, "Code:\n```\nfmt.Println(1)", false, "Code:\nfmt.Println(1)",
		mdWant{typ: domain.MessageEntityPre, text: "fmt.Println(1)"})
	checkMarkdown(t, "#hashtag and #42", false, "#hashtag and #42")
}

func TestChatBotMarkdownMalformedStaysPlain(t *testing.T) {
	for _, src := range []string{
		"**unclosed bold and `tick and [bracket",
		"a **b *c",
		"](oops)[ ** __ ~~",
		"`",
		"[",
		"**",
		"\\",
	} {
		text, entities := chatBotFormat(src, false)
		if text != strings.TrimSpace(src) || len(entities) != 0 {
			t.Fatalf("chatBotFormat(%q) = %q %+v, want unchanged plain text", src, text, entities)
		}
	}
	if text, entities := chatBotFormat("  \n\t ", false); text != "" || entities != nil {
		t.Fatalf("blank input = %q %+v", text, entities)
	}
}

func TestChatBotMarkdownStreamingDrafts(t *testing.T) {
	// An opened marker formats to the end; a half-typed closer is hidden.
	checkMarkdown(t, "Hello **wor", true, "Hello wor", mdWant{typ: domain.MessageEntityBold, text: "wor"})
	checkMarkdown(t, "Hello **world*", true, "Hello world", mdWant{typ: domain.MessageEntityBold, text: "world"})
	checkMarkdown(t, "Hello **world**", true, "Hello world", mdWant{typ: domain.MessageEntityBold, text: "world"})
	checkMarkdown(t, "Hello *", true, "Hello")
	checkMarkdown(t, "Hello _it", true, "Hello it", mdWant{typ: domain.MessageEntityItalic, text: "it"})
	checkMarkdown(t, "Run `go te", true, "Run go te", mdWant{typ: domain.MessageEntityCode, text: "go te"})
	checkMarkdown(t, "Run `", true, "Run")
	checkMarkdown(t, "See [docs](https://owpengr", true, "See docs")
	checkMarkdown(t, "See [docs]", true, "See docs")
	checkMarkdown(t, "See [do", true, "See do")
	checkMarkdown(t, "## Insta", true, "Insta", mdWant{typ: domain.MessageEntityBold, text: "Insta"})
	checkMarkdown(t, "text\n##", true, "text")
	checkMarkdown(t, "text\n-", true, "text")
	checkMarkdown(t, "Code:\n```py", true, "Code:")
	checkMarkdown(t, "Code:\n```py\nprint(1)\n``", true, "Code:\nprint(1)",
		mdWant{typ: domain.MessageEntityPre, text: "print(1)", lang: "py"})
	// Only the last line is open: earlier lines are rendered as final.
	checkMarkdown(t, "Use **kwargs\nand *b", true, "Use **kwargs\nand b",
		mdWant{typ: domain.MessageEntityItalic, text: "b"})
	checkMarkdown(t, "***x", true, "x",
		mdWant{typ: domain.MessageEntityBold, text: "x"},
		mdWant{typ: domain.MessageEntityItalic, text: "x"})

	// Every prefix of a reply renders without markers and without panics,
	// and a complete reply looks the same streamed and final.
	full := "**Hi** 🙂! Use `start.sh` and see [docs](https://owpengram.org).\n- *one*\n- ~~two~~\n```go\nx := 1\n```"
	for i := range full {
		if !utf8.RuneStart(full[i]) {
			continue
		}
		text, entities := chatBotFormat(full[:i], true)
		for _, marker := range []string{"**", "`", "](", "~~"} {
			if strings.Contains(text, marker) {
				t.Fatalf("draft of %q shows marker %q: %q", full[:i], marker, text)
			}
		}
		for _, e := range entities {
			mdEntityText(t, text, e)
		}
	}
	finalText, finalEntities := chatBotFormat(full, false)
	draftText, draftEntities := chatBotFormat(full, true)
	if finalText != draftText || !chatBotSameEntities(finalEntities, draftEntities) {
		t.Fatalf("final %q %+v != streamed %q %+v", finalText, finalEntities, draftText, draftEntities)
	}
}

func TestChatBotMarkdownRespectsMessageLimit(t *testing.T) {
	text, entities := chatBotFormat("**"+strings.Repeat("я", domain.MaxMessageTextLength+500)+"**", false)
	if n := utf8.RuneCountInString(text); n != domain.MaxMessageTextLength {
		t.Fatalf("text runes = %d, want %d", n, domain.MaxMessageTextLength)
	}
	if len(entities) != 1 || entities[0].Offset != 0 || entities[0].Length != domain.MaxMessageTextLength {
		t.Fatalf("entities = %+v, want bold clipped to the limit", entities)
	}

	// Astral characters count twice in UTF-16 but once against the limit.
	text, entities = chatBotFormat("_"+strings.Repeat("🙂", domain.MaxMessageTextLength+10)+"_", false)
	if n := utf8.RuneCountInString(text); n != domain.MaxMessageTextLength {
		t.Fatalf("emoji text runes = %d, want %d", n, domain.MaxMessageTextLength)
	}
	if len(entities) != 1 || entities[0].Length != 2*domain.MaxMessageTextLength {
		t.Fatalf("emoji entities = %+v, want italic over %d UTF-16 units", entities, 2*domain.MaxMessageTextLength)
	}

	many := strings.Repeat("**a** ", domain.MaxMessageEntityCount+50)
	if _, entities := chatBotFormat(many, false); len(entities) != domain.MaxMessageEntityCount {
		t.Fatalf("entity count = %d, want capped at %d", len(entities), domain.MaxMessageEntityCount)
	}
}

// FuzzChatBotFormat: any input, final or streamed, renders without panics,
// within the message limits, with entities inside the text.
func FuzzChatBotFormat(f *testing.F) {
	for _, seed := range []string{
		"**a** _b_ ~~c~~ `d` [e](https://f.g) # h\n- i\n> j\n```k\nl\n```",
		"***x*** __y__ [z](owpg://a?b=c) \\* \\",
		"[[a]](b)) ](( `` ``` ~~~",
		"🙂 **Привіт** 重点**x** https://a.b/c_d_",
	} {
		f.Add(seed, false)
		f.Add(seed, true)
	}
	f.Fuzz(func(t *testing.T, src string, streaming bool) {
		text, entities := chatBotFormat(src, streaming)
		if !utf8.ValidString(src) {
			return
		}
		if utf8.RuneCountInString(text) > domain.MaxMessageTextLength || len(entities) > domain.MaxMessageEntityCount {
			t.Fatalf("over limits: %d runes, %d entities", utf8.RuneCountInString(text), len(entities))
		}
		units := len(utf16.Encode([]rune(text)))
		for _, e := range entities {
			if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > units {
				t.Fatalf("entity %+v out of bounds for %q", e, text)
			}
		}
	})
}
