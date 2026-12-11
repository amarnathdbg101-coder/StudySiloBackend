package ai

import "testing"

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
	if got := BuildImageSearchQuery("DBMS", "DBMS kya hota hai"); got != "DBMS" {
		t.Errorf("got %q, want %q", got, "DBMS")
	}
	if got := BuildImageSearchQuery("General Concept", "iska example do"); got != "" {
		t.Errorf("got %q, want empty string", got)
	}
	if got := BuildImageSearchQuery("Human Heart", "Explain human heart anatomy"); got != "Human Heart" {
		t.Errorf("got %q, want %q", got, "Human Heart")
	}
}

func TestIsUsableImageURL(t *testing.T) {
	if isUsableImageURL("http://example.com/a.png") {
		t.Error("expected http:// URL to be rejected")
	}
	if isUsableImageURL("https://example.com/diagram.svg") {
		t.Error("expected raw .svg URL to be rejected")
	}
	if !isUsableImageURL("https://thumb.wikimedia.org/wikipedia/commons/thumb/4/4c/Relational_key_SVG.svg/640px-Relational_key_SVG.svg.png") {
		t.Error("expected Wikimedia .svg.png thumbnail URL to be accepted")
	}
	if isUsableImageURL("https://www.shutterstock.com/image/dbms.jpg") {
		t.Error("expected watermarked stock domain to be rejected")
	}
	if !isWikipediaUIIcon("File:Ambox_contradict.svg") {
		t.Error("expected Wikipedia UI icon to be filtered")
	}
	if isWikipediaUIIcon("File:Database_models.jpg") {
		t.Error("expected Database_models.jpg not to be filtered as UI icon")
	}
}
