package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

// TestArticleViewProjection_GetListSearch pins the full column-to-field
// mapping of the three ArticleView readers: GetArticleForUser and
// ListArticles carry cleaned_html, Search deliberately does not, and each
// call's trailing column (dup_count, rank) lands in its own field.
func TestArticleViewProjection_GetListSearch(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	u, feedID := seedUserAndFeed(t, s, "alice")

	in := models.Article{
		FeedID: feedID, GUID: "g-proj", URL: "https://x.test/proj", Title: "Zanzibar projection",
		Author: "Ann", ContentHTML: "<p>html</p>", ContentText: "text body",
		ImageURL: "https://x.test/i.png", PublishedAt: 5000, FetchedAt: 6000,
		ContentHash: "hash-proj", Tags: "go,db",
	}
	art, _, err := s.UpsertArticle(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCleanedHTML(ctx, art.ID, "<p>clean</p>"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSummary(ctx, art.ID, "the summary", "model-x"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStarred(ctx, u, art.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLater(ctx, u, art.ID, true); err != nil {
		t.Fatal(err)
	}

	want := models.ArticleView{
		Article: models.Article{
			ID: art.ID, FeedID: feedID, GUID: "g-proj", URL: "https://x.test/proj",
			Title: "Zanzibar projection", Author: "Ann", ContentHTML: "<p>html</p>",
			ContentText: "text body", CleanedHTML: "<p>clean</p>", Summary: "the summary",
			SummaryModel: "model-x", ImageURL: "https://x.test/i.png", PublishedAt: 5000,
			FetchedAt: 6000, ContentHash: "hash-proj", Tags: "go,db",
		},
		IsStarred: true,
		IsLater:   true,
	}

	got, err := s.GetArticleForUser(ctx, u, art.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetArticleForUser:\n got %+v err %v\nwant %+v", got, err, want)
	}

	list, err := s.ListArticles(ctx, u, ListArticlesQuery{})
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("ListArticles:\n got %+v err %v\nwant [%+v]", list, err, want)
	}

	if err := s.SetRead(ctx, u, []int64{art.ID}, true); err != nil {
		t.Fatal(err)
	}
	want.IsRead = true
	res, err := s.Search(ctx, u, "zanzibar", 10, 0, 0)
	if err != nil || len(res) != 1 {
		t.Fatalf("Search: got %+v err %v", res, err)
	}
	if res[0].Rank == 0 {
		t.Errorf("Search rank not scanned: %+v", res[0])
	}
	wantSearch := want
	wantSearch.CleanedHTML = ""
	if !reflect.DeepEqual(res[0].ArticleView, wantSearch) {
		t.Fatalf("Search:\n got %+v\nwant %+v", res[0].ArticleView, wantSearch)
	}
}
