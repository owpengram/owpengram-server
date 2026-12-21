package bots

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/catalog"
)

type gifCatalogTestSource struct {
	entries []domain.GifCatalogEntry
	docs    []domain.Document
}

func (s gifCatalogTestSource) ListGifCatalog(context.Context, bool) ([]domain.GifCatalogEntry, error) {
	return s.entries, nil
}
func (s gifCatalogTestSource) GetDocuments(context.Context, []int64) ([]domain.Document, error) {
	return s.docs, nil
}

func TestGifBotRanksMatchesAndReturnsPlayableDocuments(t *testing.T) {
	doc := domain.Document{ID: 9, MimeType: "video/mp4", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAnimated}, {Kind: domain.DocAttrVideo, W: 320, H: 240, Duration: 1}}}
	svc := NewService(nil, nil, nil, WithGifCatalogSource(gifCatalogTestSource{
		entries: []domain.GifCatalogEntry{{ID: 1, Title: "Dog", DocumentID: 9}, {ID: 2, Title: "Cat wave", DocumentID: 9}}, docs: []domain.Document{doc},
	}))
	got, handled, err := svc.OnInlineQuery(context.Background(), domain.GifBotUserID, 42, "cat", "", nil)
	if err != nil || !handled || got.QueryID != 0 || len(got.Results) != 2 {
		t.Fatalf("OnInlineQuery = %+v,%v,%v", got, handled, err)
	}
	if got.Results[0].ID != "2" || got.Results[0].Media == nil || got.Results[0].Media.Document.ID != 9 {
		t.Fatalf("ranked results = %+v", got.Results)
	}
}

// A catalog entry whose document is gone is skipped, not surfaced as a broken
// result or an error that empties the whole @gif picker; the other entries
// are still served.
func TestGifBotSkipsEntryWithMissingDocument(t *testing.T) {
	doc := domain.Document{ID: 9, MimeType: "video/mp4", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAnimated}, {Kind: domain.DocAttrVideo, W: 320, H: 240, Duration: 1}}}
	svc := NewService(nil, nil, nil, WithGifCatalogSource(gifCatalogTestSource{
		entries: []domain.GifCatalogEntry{{ID: 1, Title: "Missing", DocumentID: 99}, {ID: 2, Title: "Present", DocumentID: 9}},
		docs:    []domain.Document{doc},
	}))
	got, handled, err := svc.OnInlineQuery(context.Background(), domain.GifBotUserID, 42, "", "", nil)
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if len(got.Results) != 1 || got.Results[0].ID != "2" {
		t.Fatalf("results = %+v, want only the entry whose document exists", got.Results)
	}
}

// A category-icon tap sends the tapped emoji group's emoticons back as the
// query (TDesktop space-separated, Android concatenated, some builds a single
// emoticon); each shape must return exactly the GIFs of that category, in
// catalog order.
func TestGifBotCategoryTapReturnsOnlyThatCategory(t *testing.T) {
	doc := domain.Document{ID: 9, MimeType: "video/mp4", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAnimated}, {Kind: domain.DocAttrVideo, W: 320, H: 240, Duration: 1}}}
	svc := NewService(nil, nil, nil, WithGifCatalogSource(gifCatalogTestSource{
		entries: []domain.GifCatalogEntry{
			{ID: 1, Title: "Hug", DocumentID: 9, Category: "Love"},
			{ID: 2, Title: "Rage", DocumentID: 9, Category: "Anger"},
			{ID: 3, Title: "Kiss", DocumentID: 9, Category: "Love"},
			{ID: 4, Title: "Upload", DocumentID: 9},
		},
		docs: []domain.Document{doc},
	}))
	groups, _ := catalog.EmojiGroups()
	var love, anger, silly []string
	for _, g := range groups {
		switch g.Title {
		case "Love":
			love = g.Emoticons
		case "Anger":
			anger = g.Emoticons
		case "Silly":
			silly = g.Emoticons
		}
	}
	if len(love) == 0 || len(anger) == 0 || len(silly) == 0 {
		t.Fatalf("emoji groups lack Love/Anger/Silly: %+v", groups)
	}
	ids := func(query string) []string {
		t.Helper()
		got, handled, err := svc.OnInlineQuery(context.Background(), domain.GifBotUserID, 42, query, "", nil)
		if err != nil || !handled {
			t.Fatalf("query %q: handled=%v err=%v", query, handled, err)
		}
		out := make([]string, 0, len(got.Results))
		for _, r := range got.Results {
			out = append(out, r.ID)
		}
		return out
	}
	for _, q := range []string{strings.Join(love, " "), strings.Join(love, ""), love[0]} {
		if got := ids(q); strings.Join(got, ",") != "1,3" {
			t.Fatalf("Love tap %q = %v, want [1 3]", q, got)
		}
	}
	if got := ids(strings.Join(anger, " ")); strings.Join(got, ",") != "2" {
		t.Fatalf("Anger tap = %v, want [2]", got)
	}
	// Nothing is tagged Silly: the picker stays empty instead of showing the
	// whole catalog under that category.
	if got := ids(strings.Join(silly, "")); len(got) != 0 {
		t.Fatalf("Silly tap = %v, want no results", got)
	}
	// A typed word is a title search over everything, categorized or not.
	if got := ids("upload"); len(got) != 4 || got[0] != "4" {
		t.Fatalf("text search = %v, want the title match first and the rest after", got)
	}
}
