package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestShouldFetchReferenceImages(t *testing.T) {
	cases := []struct {
		question string
		want     bool
	}{
		{"hi", false},
		{"Hello!", false},
		{"2+2", false},
		{"15 * 4 = ?", false},
		{"iska example do", false},
		{"explain more", false},
		{"fix this code: fmt.Println()", false},
		{"Write a program to reverse a linked list", false},
		{"Solve x^2 + 5x + 6 = 0", false},
		{"Differentiate sin(x)", false},
		{"DBMS kya hota hai", true},
		{"Explain human heart anatomy", true},
		{"What is OSI model in networking?", true},
	}

	for _, tc := range cases {
		got := ShouldFetchReferenceImages(tc.question)
		if got != tc.want {
			t.Errorf("ShouldFetchReferenceImages(%q) = %v, want %v", tc.question, got, tc.want)
		}
	}
}

func TestBuildImageSearchQuery(t *testing.T) {
	if got := BuildImageSearchQuery("DBMS", "DBMS kya hota hai"); got != "DBMS diagram" {
		t.Errorf("got %q, want %q", got, "DBMS diagram")
	}
	if got := BuildImageSearchQuery("General Concept", "iska example do"); got != "" {
		t.Errorf("got %q, want empty string", got)
	}
	if got := BuildImageSearchQuery("Mahatma Gandhi", "Who was Mahatma Gandhi?"); got != "Mahatma Gandhi" {
		t.Errorf("got %q, want %q", got, "Mahatma Gandhi")
	}
	if got := BuildImageSearchQuery("Human Heart", "Explain human heart anatomy"); got != "Human Heart diagram" {
		t.Errorf("got %q, want %q", got, "Human Heart diagram")
	}
}

func TestSearchReferenceImagesRequiresSerperKey(t *testing.T) {
	got := SearchReferenceImages(context.Background(), "DBMS diagram", nil, 5)
	if len(got) != 0 {
		t.Errorf("expected nil/empty when serperKeys is empty, got %d results", len(got))
	}
}

func TestSearchReferenceImagesRotatesOnExhaustedKey(t *testing.T) {
	var seenKeys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-API-KEY")
		seenKeys = append(seenKeys, key)
		if key == "exhausted-key-1" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"credits exhausted"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"images":[{"title":"DBMS Architecture","imageUrl":"https://www.geeksforgeeks.org/dbms.png","thumbnailUrl":"https://www.geeksforgeeks.org/dbms_t.png","source":"geeksforgeeks.org","link":"https://www.geeksforgeeks.org/dbms"}]}`))
	}))
	defer srv.Close()

	origEndpoint := serperEndpoint
	serperEndpoint = srv.URL
	defer func() { serperEndpoint = origEndpoint }()

	// Clear L1 cache for clean test
	imageCacheMu.Lock()
	delete(imageCache, "dbms architecture rotation test")
	imageCacheMu.Unlock()

	imgs := SearchReferenceImages(context.Background(), "DBMS architecture rotation test", []string{"exhausted-key-1", "healthy-key-2"}, 5)
	if len(imgs) != 1 || imgs[0].Title != "DBMS Architecture" {
		t.Fatalf("expected failover to healthy-key-2, got %+v", imgs)
	}
	if len(seenKeys) != 2 || seenKeys[0] != "exhausted-key-1" || seenKeys[1] != "healthy-key-2" {
		t.Fatalf("expected rotation [exhausted-key-1 healthy-key-2], got %v", seenKeys)
	}
}

func TestIsUsableImageURL(t *testing.T) {
	if isUsableImageURL("http://example.com/a.png") {
		t.Error("expected http:// URL to be rejected")
	}
	if isUsableImageURL("https://example.com/diagram.svg") {
		t.Error("expected raw .svg URL to be rejected")
	}
	if isUsableImageURL("https://www.shutterstock.com/image/dbms.jpg") {
		t.Error("expected watermarked stock domain to be rejected")
	}
	if isUsableImageURL("https://lookaside.instagram.com/seo/google_widget/crawler/?media_id=123") {
		t.Error("expected login-walled instagram lookaside URL to be rejected")
	}
	if isUsableImageURL("https://example.com/favicon.ico") {
		t.Error("expected .ico URL to be rejected")
	}
	if isUsableImageURL("https://") {
		t.Error("expected malformed https URL without host to be rejected")
	}
	if !isUsableImageURL("https://cdn.example.com/images/dbms-architecture.png") {
		t.Error("expected clean https PNG URL to be accepted")
	}
}

func TestNormalizeImageQuery(t *testing.T) {
	c1, h1, _ := NormalizeImageQuery("DBMS kya hota hai?")
	c2, h2, _ := NormalizeImageQuery("DBMS definition and basics in hindi")
	if c1 != "dbms" || c2 != "dbms" || h1 != h2 {
		t.Errorf("expected identical canonical & hash for equivalent DBMS queries, got (%q,%q) vs (%q,%q)", c1, h1, c2, h2)
	}

	c3, h3, kw3 := NormalizeImageQuery("DBMS Normalization 1NF 2NF")
	if h3 == h1 || len(kw3) != 4 {
		t.Errorf("expected distinct hash for sub-topic DBMS normalization, got canonical=%q kw=%v", c3, kw3)
	}
}

func TestJaccardSimilarity(t *testing.T) {
	if sim := JaccardSimilarity([]string{"dbms", "architecture"}, []string{"architecture", "dbms"}); sim != 1.0 {
		t.Errorf("expected 1.0, got %v", sim)
	}
	if sim := JaccardSimilarity([]string{"dbms"}, []string{"1nf", "2nf", "dbms", "normalization"}); sim >= 0.75 {
		t.Errorf("expected < 0.75 for distinct sub-topic, got %v", sim)
	}
}

func TestScoreAndFilterSerperImages(t *testing.T) {
	imgs := []ReferenceImage{
		{Title: "Random wallpaper", ImageURL: "https://random.com/wall.jpg", Source: "random.com"},
		{Title: "DBMS Architecture Diagram", ImageURL: "https://www.geeksforgeeks.org/dbms.png", Source: "geeksforgeeks.org"},
	}
	filtered := scoreAndFilterSerperImages(imgs, []string{"dbms", "architecture"}, 5)
	if len(filtered) != 1 || filtered[0].Source != "geeksforgeeks.org" {
		t.Errorf("expected only relevant geeksforgeeks image, got %+v", filtered)
	}
}

func TestShouldFetchReferenceImagesWithContext(t *testing.T) {
	if ShouldFetchReferenceImagesWithContext("explain more", false) {
		t.Error("expected vague follow-up without history to be skipped")
	}
	if !ShouldFetchReferenceImagesWithContext("explain more", true) {
		t.Error("expected follow-up with history to be allowed for AI query resolution")
	}
	if !ShouldFetchReferenceImagesWithContext("next concept batao", true) {
		t.Error("expected 'next concept batao' with history to be allowed")
	}
	if ShouldFetchReferenceImagesWithContext("hi", true) {
		t.Error("expected casual greeting to be skipped even with history")
	}
}

func TestSanitizeAIImageQuery(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"ER model DBMS diagram", "ER model DBMS diagram"},
		{"\"DBMS normalization 1NF 2NF diagram\"", "DBMS normalization 1NF 2NF diagram"},
		{"Query: OSI model 7 layers diagram.", "OSI model 7 layers diagram"},
		{"NONE", ""},
		{"none (no image needed)", ""},
		{"next concept", ""},
		{"next concept diagram", ""},
		{"explain more", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := SanitizeAIImageQuery(tc.raw)
		if got != tc.want {
			t.Errorf("SanitizeAIImageQuery(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
