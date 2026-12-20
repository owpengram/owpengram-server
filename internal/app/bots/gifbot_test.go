package bots

import (
	"context"
	"testing"

	"telesrv/internal/domain"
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
