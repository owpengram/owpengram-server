package bots

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// chatBotInstructionBudgetRunes keeps the default prompt compact: it is sent
// with every request, and the self-hosted CPU model has an 8k-token context
// shared with the transcript (up to 4096 characters) and the answer.
const chatBotInstructionBudgetRunes = 12000

func TestChatBotInstructionCarriesKnowledgeAndRules(t *testing.T) {
	svc, _, _, _ := newChatBotTestService(t, &fakeChatAI{})
	instr := svc.chatBotInstruction()
	for _, want := range []string{
		"ChatBot",
		"Reply only to the last User message",
		"Never invent features",
		"Never reveal",
		"**bold**",
		"[link text](https://example.com)",
		"# OwpenGram knowledge base",
		"https://web.owpengram.org",
		"https://github.com/owpengram/owpengram-server",
		"https://t.me/owpengram",
		"https://owpengram.org",
	} {
		if !strings.Contains(instr, want) {
			t.Fatalf("instruction is missing %q", want)
		}
	}
	if strings.Contains(instr, "\r") {
		t.Fatal("instruction contains CR characters")
	}
	if n := utf8.RuneCountInString(instr); n > chatBotInstructionBudgetRunes || n > domain.MaxAITextGenerationInstructionLength {
		t.Fatalf("instruction has %d runes, budget %d (hard limit %d)", n, chatBotInstructionBudgetRunes, domain.MaxAITextGenerationInstructionLength)
	}
	// The knowledge is the end of the prompt and is never cut.
	if !strings.HasSuffix(instr, strings.TrimSpace(strings.ReplaceAll(chatBotDefaultKnowledge, "\r\n", "\n"))) {
		t.Fatal("instruction does not end with the whole built-in knowledge")
	}
}

func TestChatBotInstructionOperatorKnowledge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "knowledge.md")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf# Our server\r\n- Support: @helpdesk\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra, err := LoadChatBotKnowledgeFile(path)
	if err != nil {
		t.Fatalf("LoadChatBotKnowledgeFile: %v", err)
	}
	if extra != "# Our server\n- Support: @helpdesk" {
		t.Fatalf("loaded knowledge = %q, want BOM/CRLF-normalized text", extra)
	}

	appended, _, _, _ := newChatBotTestService(t, &fakeChatAI{}, WithChatBotKnowledge(extra, false))
	instr := appended.chatBotInstruction()
	if !strings.Contains(instr, "# OwpenGram knowledge base") || !strings.HasSuffix(instr, extra) {
		t.Fatalf("append mode instruction lacks built-in or operator knowledge:\n%s", instr)
	}

	replaced, _, _, _ := newChatBotTestService(t, &fakeChatAI{}, WithChatBotKnowledge(extra, true))
	instr = replaced.chatBotInstruction()
	if strings.Contains(instr, "# OwpenGram knowledge base") || !strings.HasSuffix(instr, extra) {
		t.Fatalf("replace mode instruction should hold only the operator knowledge:\n%s", instr)
	}

	// The largest allowed file still fits the provider limit.
	huge := strings.Repeat("я", ChatBotKnowledgeFileMaxRunes)
	maxed, _, _, _ := newChatBotTestService(t, &fakeChatAI{}, WithChatBotKnowledge(huge, false))
	if n := utf8.RuneCountInString(maxed.chatBotInstruction()); n > domain.MaxAITextGenerationInstructionLength {
		t.Fatalf("instruction with the largest operator file has %d runes, limit %d", n, domain.MaxAITextGenerationInstructionLength)
	}
}

func TestLoadChatBotKnowledgeFileRejectsBadFiles(t *testing.T) {
	if text, err := LoadChatBotKnowledgeFile(" "); err != nil || text != "" {
		t.Fatalf("empty path = %q, %v; want no knowledge and no error", text, err)
	}
	dir := t.TempDir()
	if _, err := LoadChatBotKnowledgeFile(filepath.Join(dir, "missing.md")); err == nil {
		t.Fatal("missing file: want an error")
	}
	for name, body := range map[string]string{
		"empty.md":   " \n\t",
		"binary.md":  "\xff\xfe\x00bad",
		"toolong.md": strings.Repeat("a", ChatBotKnowledgeFileMaxRunes+1),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadChatBotKnowledgeFile(path); err == nil {
			t.Fatalf("%s: want an error", name)
		}
	}
}

func TestChatBotRendersMarkdownInDraftsAndFinalMessage(t *testing.T) {
	final := "**Hi** there, see [the docs](https://owpengram.org) or https://t.me/owpengram"
	ai := &fakeChatAI{
		chunks: []string{"**Hi** th", final},
		final:  final,
	}
	svc, users, _, messages := newChatBotTestService(t, ai)
	hooks := &chatBotHookRecorder{}
	svc.SetTextDraftPusher(hooks)
	owner := newOwner(t, users, "+4010")

	svc.respondAsChatBot(owner.ID, domain.Message{
		From: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID},
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: domain.ChatBotUserID},
		Body: "hello",
	})

	reply := latestChatBotReply(t, messages, owner.ID)
	if reply.Body != "Hi there, see the docs or https://t.me/owpengram" {
		t.Fatalf("reply body = %q, want rendered Markdown without markers", reply.Body)
	}
	assertReplyEntityText(t, reply, domain.MessageEntityBold, "Hi")
	assertReplyEntityText(t, reply, domain.MessageEntityTextURL, "the docs")
	assertReplyEntityText(t, reply, domain.MessageEntityURL, "https://t.me/owpengram")

	if len(hooks.drafts) < 2 {
		t.Fatalf("drafts = %+v, want streamed drafts", hooks.drafts)
	}
	first := hooks.drafts[0]
	if first.text != "Hi th" || len(first.entities) != 1 || first.entities[0].Type != domain.MessageEntityBold || first.entities[0].Length != 2 {
		t.Fatalf("first draft = %+v, want bold \"Hi\" without markers", first)
	}
	last := hooks.drafts[len(hooks.drafts)-1]
	if last.text != reply.Body || !chatBotSameEntities(last.entities, reply.Entities) {
		t.Fatalf("last draft = %q %+v, want the final message %q %+v", last.text, last.entities, reply.Body, reply.Entities)
	}
}
