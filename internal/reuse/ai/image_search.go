package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ReferenceImage represents a single web image result displayed in the chat image row.
type ReferenceImage struct {
	Title        string `json:"title"`
	ImageURL     string `json:"image_url"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
	Source       string `json:"source,omitempty"`
	Link         string `json:"link,omitempty"`
}

type imageCacheEntry struct {
	images    []ReferenceImage
	expiresAt time.Time
}

const (
	imageCacheTTL     = 24 * time.Hour
	imageCacheMaxSize = 500
	imageHTTPTimeout  = 4 * time.Second
)

var (
	imageSearchHTTPClient = &http.Client{
		Timeout: imageHTTPTimeout,
	}

	imageCacheMu sync.RWMutex
	imageCache   = make(map[string]imageCacheEntry)
)

// blockedImageDomains filters out watermarked stock sites and low-value icon hosts.
var blockedImageDomains = []string{
	"shutterstock.com",
	"istockphoto.com",
	"gettyimages.com",
	"alamy.com",
	"123rf.com",
	"dreamstime.com",
	"depositphotos.com",
	"vecteezy.com",
	"stock.adobe.com",
}

// wikipediaIconSubstrings filters out Wikipedia/Wikimedia UI icons, maintenance badges, and logos.
var wikipediaIconSubstrings = []string{
	"ambox",
	"commons-logo",
	"wikibooks",
	"wikiquote",
	"wikisource",
	"wikiversity",
	"wiktionary",
	"wikimedia",
	"wikipedia",
	"oojs",
	"question_book",
	"question book",
	"semi-protection",
	"symbol_category",
	"symbol category",
	"symbol_question",
	"symbol question",
	"people_icon",
	"people icon",
	"global_thinking",
	"global thinking",
	"edit-ltr",
	"padlock",
	"disambig",
	"crystal_clear",
	"folder_hexagonal",
	"portal-",
	"speakerlink",
	"loudspeaker",
	"flag_of",
	"nuvola_",
	"gnome-",
	"gtk-",
	"red_pog",
	"blue_pog",
	"increase2",
	"decrease2",
	"steady2",
}

// ShouldFetchReferenceImages decides with zero-LLM-latency whether a chat question
// benefits from an educational reference image row.
func ShouldFetchReferenceImages(question string) bool {
	trimmed := strings.TrimSpace(question)
	if len(trimmed) < 3 {
		return false
	}

	lower := strings.ToLower(trimmed)

	// Skip casual greetings / small talk
	smallTalk := []string{
		"hi", "hii", "hello", "hey", "heyy", "namaste", "thanks", "thank you",
		"ok", "okay", "bye", "good morning", "good night", "how are you",
		"kya haal hai", "kaun ho tum", "who are you",
	}
	for _, phrase := range smallTalk {
		if lower == phrase || lower == phrase+"!" || lower == phrase+"?" {
			return false
		}
	}

	// Skip vague follow-up prompts that have no standalone topic
	vagueFollowUps := []string{
		"explain more", "tell me more", "give example", "give an example",
		"example do", "iska example do", "aur batao", "samjhao",
		"in detail", "short me batao", "summarize", "summary",
	}
	for _, phrase := range vagueFollowUps {
		if lower == phrase || lower == phrase+"?" {
			return false
		}
	}

	// Skip pure arithmetic / simple numeric expressions (e.g. "2+2", "15 * 4 = ?")
	hasLetter := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= 0x0900 && r <= 0x097F) {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return false
	}

	// Skip pure code-debugging / translation / formatting utility requests unless they ask for visuals
	wantsVisual := strings.Contains(lower, "image") ||
		strings.Contains(lower, "photo") ||
		strings.Contains(lower, "picture") ||
		strings.Contains(lower, "diagram") ||
		strings.Contains(lower, "architecture") ||
		strings.Contains(lower, "structure") ||
		strings.Contains(lower, "anatomy")

	if !wantsVisual && (strings.HasPrefix(lower, "fix this code") ||
		strings.HasPrefix(lower, "debug this") ||
		strings.HasPrefix(lower, "translate ") ||
		strings.HasPrefix(lower, "rewrite ")) {
		return false
	}

	return true
}

// technicalDiagramTerms are short acronyms/concepts that benefit from appending "diagram"
// when searching web image engines (like Serper/Google Images).
var technicalDiagramTerms = map[string]bool{
	"dbms": true, "rdbms": true, "osi": true, "tcp": true, "udp": true,
	"http": true, "https": true, "dns": true, "sql": true, "api": true,
	"cpu": true, "ram": true, "rom": true, "alu": true, "uml": true,
	"bst": true, "avl": true, "dfa": true, "nfa": true, "fsm": true,
	"er": true, "mvc": true, "rest": true, "os": true, "ip": true,
}

// BuildImageSearchQuery constructs a clean canonical concept query.
// Returns "" if no concrete educational concept could be extracted.
func BuildImageSearchQuery(canonicalConcept, rawQuestion string) string {
	concept := strings.TrimSpace(canonicalConcept)
	if concept == "" || strings.EqualFold(concept, "General Concept") {
		return ""
	}
	if len(concept) > 80 {
		concept = strings.TrimSpace(concept[:80])
	}
	return concept
}

func buildSerperImageQuery(concept, rawQuestion string) string {
	lower := strings.ToLower(concept)
	if strings.Contains(lower, "diagram") ||
		strings.Contains(lower, "photo") ||
		strings.Contains(lower, "image") ||
		strings.Contains(lower, "architecture") {
		return concept
	}
	words := strings.Fields(lower)
	rawLower := strings.ToLower(rawQuestion)
	hasTechAcronym := len(words) <= 2 && func() bool {
		for _, w := range words {
			if technicalDiagramTerms[w] {
				return true
			}
		}
		return false
	}()
	wantsStructure := strings.Contains(rawLower, "architecture") ||
		strings.Contains(rawLower, "structure") ||
		strings.Contains(rawLower, "cycle") ||
		strings.Contains(rawLower, "anatomy")

	if hasTechAcronym || (wantsStructure && len(words) <= 3) {
		return concept + " diagram"
	}
	return concept
}

// SearchReferenceImages fetches relevant educational images using a hybrid pipeline:
// 1) In-memory 24h TTL cache (0ms latency, saves quota)
// 2) Serper.dev Google Images API (when serperKey is configured)
// 3) Free Wikipedia exact-article images fallback (when serperKey is empty or fails)
func SearchReferenceImages(ctx context.Context, concept, serperKey string, maxResults int) []ReferenceImage {
	cleanConcept := strings.TrimSpace(concept)
	if cleanConcept == "" || strings.EqualFold(cleanConcept, "General Concept") {
		return nil
	}
	if maxResults <= 0 {
		maxResults = 5
	}

	cacheKey := strings.ToLower(cleanConcept)
	if cached, ok := getCachedImages(cacheKey); ok {
		if len(cached) > maxResults {
			return cached[:maxResults]
		}
		return cached
	}

	searchCtx, cancel := context.WithTimeout(ctx, imageHTTPTimeout)
	defer cancel()

	var results []ReferenceImage
	if strings.TrimSpace(serperKey) != "" {
		serperQuery := buildSerperImageQuery(cleanConcept, cleanConcept)
		results = searchSerperImages(searchCtx, serperQuery, strings.TrimSpace(serperKey), maxResults)
	}

	// Automatic free fallback: fetch images directly from the exact matching Wikipedia article
	if len(results) == 0 {
		results = searchWikipediaArticleImages(searchCtx, cleanConcept, maxResults)
	}

	if len(results) > 0 {
		setCachedImages(cacheKey, results)
	}

	return results
}

func getCachedImages(key string) ([]ReferenceImage, bool) {
	imageCacheMu.RLock()
	entry, ok := imageCache[key]
	imageCacheMu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	out := make([]ReferenceImage, len(entry.images))
	copy(out, entry.images)
	return out, true
}

func setCachedImages(key string, images []ReferenceImage) {
	imageCacheMu.Lock()
	defer imageCacheMu.Unlock()

	if len(imageCache) >= imageCacheMaxSize {
		now := time.Now()
		for k, v := range imageCache {
			if now.After(v.expiresAt) {
				delete(imageCache, k)
			}
		}
		if len(imageCache) >= imageCacheMaxSize {
			for k := range imageCache {
				delete(imageCache, k)
				break
			}
		}
	}

	copied := make([]ReferenceImage, len(images))
	copy(copied, images)
	imageCache[key] = imageCacheEntry{
		images:    copied,
		expiresAt: time.Now().Add(imageCacheTTL),
	}
}

func searchSerperImages(ctx context.Context, query, apiKey string, maxResults int) []ReferenceImage {
	reqBody, err := json.Marshal(map[string]any{
		"q":    query,
		"num":  maxResults * 2,
		"safe": "active",
	})
	if err != nil {
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://google.serper.dev/images", bytes.NewReader(reqBody))
	if err != nil {
		return nil
	}
	req.Header.Set("X-API-KEY", apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := imageSearchHTTPClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		Images []struct {
			Title        string `json:"title"`
			ImageURL     string `json:"imageUrl"`
			ThumbnailURL string `json:"thumbnailUrl"`
			Source       string `json:"source"`
			Link         string `json:"link"`
			ImageWidth   int    `json:"imageWidth"`
			ImageHeight  int    `json:"imageHeight"`
		} `json:"images"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil
	}

	results := make([]ReferenceImage, 0, maxResults)
	seen := make(map[string]bool)

	for _, item := range parsed.Images {
		imgURL := strings.TrimSpace(item.ImageURL)
		thumbURL := strings.TrimSpace(item.ThumbnailURL)
		if !isUsableImageURL(imgURL) {
			continue
		}
		if item.ImageWidth > 0 && item.ImageWidth < 180 {
			continue
		}
		if item.ImageHeight > 0 && item.ImageHeight < 120 {
			continue
		}
		if seen[imgURL] {
			continue
		}
		seen[imgURL] = true

		if !isUsableImageURL(thumbURL) {
			thumbURL = imgURL
		}

		source := strings.TrimSpace(item.Source)
		if source == "" {
			source = extractDomain(item.Link)
			if source == "" {
				source = extractDomain(imgURL)
			}
		}

		results = append(results, ReferenceImage{
			Title:        strings.TrimSpace(item.Title),
			ImageURL:     imgURL,
			ThumbnailURL: thumbURL,
			Source:       source,
			Link:         strings.TrimSpace(item.Link),
		})
		if len(results) >= maxResults {
			break
		}
	}

	return results
}

// searchWikipediaArticleImages resolves the exact Wikipedia article for the concept
// and extracts only the high-resolution educational diagrams/photos embedded inside that article.
func searchWikipediaArticleImages(ctx context.Context, concept string, maxResults int) []ReferenceImage {
	// 1. Try direct title + redirect resolution first (e.g. "DBMS" -> "Database")
	results := fetchImagesFromWikipediaTitle(ctx, concept, maxResults)
	if len(results) > 0 {
		return results
	}

	// 2. Resolve best matching Wikipedia article title via OpenSearch
	resolvedTitle := resolveWikipediaTitle(ctx, concept)
	if resolvedTitle == "" || strings.EqualFold(resolvedTitle, concept) {
		return nil
	}
	return fetchImagesFromWikipediaTitle(ctx, resolvedTitle, maxResults)
}

func resolveWikipediaTitle(ctx context.Context, concept string) string {
	endpoint := fmt.Sprintf(
		"https://en.wikipedia.org/w/api.php?action=opensearch&search=%s&limit=3&redirects=resolve&format=json",
		url.QueryEscape(concept),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "StudySilo/1.0 (https://studysilo.in; educational-app)")

	resp, err := imageSearchHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ""
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return ""
	}

	// OpenSearch returns [query, [titles], [descriptions], [urls]]
	var raw []json.RawMessage
	if err := json.Unmarshal(bodyBytes, &raw); err != nil || len(raw) < 2 {
		return ""
	}

	var titles []string
	if err := json.Unmarshal(raw[1], &titles); err != nil || len(titles) == 0 {
		return ""
	}

	for _, candidate := range titles {
		lower := strings.ToLower(candidate)
		if strings.Contains(lower, "disambiguation") || strings.HasPrefix(lower, "list of ") {
			continue
		}
		if sharesKeyword(concept, candidate) {
			return candidate
		}
	}
	return ""
}

func fetchImagesFromWikipediaTitle(ctx context.Context, title string, maxResults int) []ReferenceImage {
	endpoint := fmt.Sprintf(
		"https://en.wikipedia.org/w/api.php?action=query&titles=%s&redirects=1&generator=images&gimlimit=25&prop=imageinfo&iiprop=url|mime|size&iiurlwidth=640&format=json&origin=*",
		url.QueryEscape(title),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "StudySilo/1.0 (https://studysilo.in; educational-app)")

	resp, err := imageSearchHTTPClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		Query struct {
			Pages map[string]struct {
				Title     string `json:"title"`
				ImageInfo []struct {
					URL            string `json:"url"`
					ThumbURL       string `json:"thumburl"`
					ThumbWidth     int    `json:"thumbwidth"`
					ThumbHeight    int    `json:"thumbheight"`
					DescriptionURL string `json:"descriptionurl"`
				} `json:"imageinfo"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil
	}

	results := make([]ReferenceImage, 0, maxResults)
	seen := make(map[string]bool)

	for _, page := range parsed.Query.Pages {
		if len(page.ImageInfo) == 0 || isWikipediaUIIcon(page.Title) {
			continue
		}
		info := page.ImageInfo[0]
		thumb := strings.TrimSpace(info.ThumbURL)
		if !isUsableImageURL(thumb) {
			continue
		}
		if info.ThumbWidth > 0 && info.ThumbWidth < 220 {
			continue
		}
		if info.ThumbHeight > 0 && info.ThumbHeight < 140 {
			continue
		}
		if seen[thumb] {
			continue
		}
		seen[thumb] = true

		cleanTitle := cleanWikimediaFileTitle(page.Title)
		fullURL := strings.TrimSpace(info.URL)
		if !isUsableImageURL(fullURL) {
			fullURL = thumb
		}

		results = append(results, ReferenceImage{
			Title:        cleanTitle,
			ImageURL:     fullURL,
			ThumbnailURL: thumb,
			Source:       "wikipedia.org",
			Link:         strings.TrimSpace(info.DescriptionURL),
		})
		if len(results) >= maxResults {
			break
		}
	}

	return results
}

func isWikipediaUIIcon(fileTitle string) bool {
	lower := strings.ToLower(fileTitle)
	for _, sub := range wikipediaIconSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func cleanWikimediaFileTitle(fileTitle string) string {
	clean := strings.TrimPrefix(strings.TrimSpace(fileTitle), "File:")
	if dotIdx := strings.LastIndex(clean, "."); dotIdx > 0 {
		clean = clean[:dotIdx]
	}
	clean = strings.ReplaceAll(clean, "_", " ")
	clean = strings.TrimSuffix(clean, " SVG")
	clean = strings.TrimSuffix(clean, " svg")
	return strings.TrimSpace(clean)
}

func sharesKeyword(query, candidate string) bool {
	qWords := strings.Fields(strings.ToLower(query))
	cLower := strings.ToLower(candidate)
	for _, w := range qWords {
		if len(w) >= 3 && strings.Contains(cLower, w) {
			return true
		}
	}
	return false
}

func isUsableImageURL(raw string) bool {
	if raw == "" || !strings.HasPrefix(raw, "https://") {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "data:") {
		return false
	}
	// Strip query string before checking file extension so Wikimedia .svg.png thumbnails are allowed
	pathOnly := lower
	if qIdx := strings.Index(pathOnly, "?"); qIdx != -1 {
		pathOnly = pathOnly[:qIdx]
	}
	if strings.HasSuffix(pathOnly, ".svg") || strings.HasSuffix(pathOnly, ".pdf") {
		return false
	}
	for _, domain := range blockedImageDomains {
		if strings.Contains(lower, domain) {
			return false
		}
	}
	return true
}

func extractDomain(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.")
}
