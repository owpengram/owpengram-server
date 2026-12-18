package domain

import (
	"reflect"
	"testing"
)

func TestBotCommandBucketOrder(t *testing.T) {
	private := BotCommandBucketsForPrivateChat(42, "uk")
	wantPrivate := []BotCommandBucket{
		{Scope: "chat:user:42", LangCode: "uk"}, {Scope: "chat:user:42"},
		{Scope: "all_private_chats", LangCode: "uk"}, {Scope: "all_private_chats"},
		{Scope: "default", LangCode: "uk"}, {Scope: "default"},
	}
	if !reflect.DeepEqual(private, wantPrivate) {
		t.Fatalf("private order = %#v", private)
	}
	admin := BotCommandBucketsForGroup(7, 42, true, "")
	wantAdmin := []BotCommandBucket{
		{Scope: "chat_member:channel:7:42"}, {Scope: "chat_administrators:channel:7"}, {Scope: "chat:channel:7"},
		{Scope: "all_chat_administrators"}, {Scope: "all_group_chats"}, {Scope: "default"},
	}
	if !reflect.DeepEqual(admin, wantAdmin) {
		t.Fatalf("admin order = %#v", admin)
	}
	member := BotCommandBucketsForGroup(7, 42, false, "")
	wantMember := []BotCommandBucket{
		{Scope: "chat_member:channel:7:42"}, {Scope: "chat:channel:7"}, {Scope: "all_group_chats"}, {Scope: "default"},
	}
	if !reflect.DeepEqual(member, wantMember) {
		t.Fatalf("member order = %#v", member)
	}
}

func TestBotLangCodes(t *testing.T) {
	for raw, want := range map[string]string{"en": "en", "pt-br": "pt", "zh_hans": "zh", "": "", "english": "", "UK": "uk"} {
		if got := BotLangCodeFromClient(raw); got != want {
			t.Fatalf("BotLangCodeFromClient(%q) = %q, want %q", raw, got, want)
		}
	}
	if _, ok := NormalizeBotCommandLangCode("ukr"); ok {
		t.Fatal("three-letter code accepted")
	}
}
