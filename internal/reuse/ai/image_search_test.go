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
	if got := BuildImageSearchQuery("DBMS", "DBMS kya hota hai"); got != "DBMS diagram" {
		t.Errorf("got %q, want %q", got, "DBMS diagram")
	}
	if got := BuildImageSearchQuery("Mahatma Gandhi", "Who was Mahatma Gandhi?"); got != "Mahatma Gandhi" {
		t.Errorf("got %q, want %q", got, "Mahatma Gandhi")
	}
	if got := BuildImageSearchQuery("Human Heart", "Explain human heart anatomy"); got != "Human Heart diagram" {
		t.Errorf("got %q, want %q", got, "Human Heart diagram")
	}
}

func TestIsUsableImageURL(t *testing.T) {
	if isUsableImageURL("http://example.com/a.png") {
		t.Error("expected http:// URL to be rejected")
	}
	if isUsableImageURL("https://example.com/diagram.svg") {
		t.Error("expected .svg URL to be rejected")
	}
	if isUsableImageURL("https://www.shutterstock.com/image/dbms.jpg") {
		t.Error("expected watermarked stock domain to be rejected")
	}
	if !isUsableImageURL("https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Dbms.png/640px-Dbms.png") {
		t.Error("expected clean https PNG thumbnail to be accepted")
	}
}
