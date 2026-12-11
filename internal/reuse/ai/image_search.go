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
	imageHTTPTimeout  = 3 * time.Second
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
// when searching for educational visuals, avoiding awkward queries for people/places.
var technicalDiagramTerms = map[string]bool{
	"dbms": true, "rdbms": true, "osi": true, "tcp": true, "udp": true,
	"http": true, "https": true, "dns": true, "sql": true, "api": true,
	"cpu": true, "ram": true, "rom": true, "alu": true, "uml": true,
	"bst": true, "avl": true, "dfa": true, "nfa": true, "fsm": true,
	"er": true, "mvc": true, "rest": true, "os": true, "ip": true,
}

// BuildImageSearchQuery constructs a clean, high-precision educational image search query
// from the canonical concept and raw question.
func BuildImageSearchQuery(canonicalConcept, rawQuestion string) string {
	concept := strings.TrimSpace(canonicalConcept)
	if concept == "" || strings.EqualFold(concept, "General Concept") {
		concept = strings.TrimSpace(rawQuestion)
	}
	if len(concept) > 80 {
		concept = strings.TrimSpace(concept[:80])
	}
	if concept == "" {
		return ""
	}

	lower := strings.ToLower(concept)
	if strings.Contains(lower, "diagram") ||
		strings.Contains(lower, "photo") ||
		strings.Contains(lower, "image") ||
		strings.Contains(lower, "architecture") {
		return concept
	}

	// Only append "diagram" for short technical acronyms or explicit architecture/cycle/process questions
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
// 3) Free Wikipedia/Wikimedia PageImages API fallback (when serperKey is empty or fails)
func SearchReferenceImages(ctx context.Context, query, serperKey string, maxResults int) []ReferenceImage {
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" {
		return nil
	}
	if maxResults <= 0 {
		maxResults = 5
	}

	cacheKey := strings.ToLower(cleanQuery)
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
		results = searchSerperImages(searchCtx, cleanQuery, strings.TrimSpace(serperKey), maxResults)
	}

	// Automatic free fallback if Serper is not configured or returned nothing
	if len(results) == 0 {
		results = searchWikipediaImages(searchCtx, cleanQuery, maxResults)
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
		// If still full, evict one arbitrary entry to keep memory bounded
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

func searchWikipediaImages(ctx context.Context, query string, maxResults int) []ReferenceImage {
	// Wikipedia Search + PageImages returns crisp PNG/JPEG thumbnails (pithumbsize=640)
	// even for SVG diagrams, making them directly renderable in Flutter Image.network.
	endpoint := fmt.Sprintf(
		"https://en.wikipedia.org/w/api.php?action=query&generator=search&gsrsearch=%s&gsrlimit=%d&prop=pageimages|info&inprop=url&pithumbsize=640&format=json&origin=*",
		url.QueryEscape(query),
		maxResults*2,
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
				Index     int    `json:"index"`
				FullURL   string `json:"fullurl"`
				Thumbnail struct {
					Source string `json:"source"`
					Width  int    `json:"width"`
					Height int    `json:"height"`
				} `json:"thumbnail"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil
	}

	// Collect and order by Wikipedia search relevance index
	type indexedPage struct {
		index int
		img   ReferenceImage
	}
	var ordered []indexedPage
	for _, page := range parsed.Query.Pages {
		thumb := strings.TrimSpace(page.Thumbnail.Source)
		if !isUsableImageURL(thumb) {
			continue
		}
		if page.Thumbnail.Width > 0 && page.Thumbnail.Width < 120 {
			continue
		}
		ordered = append(ordered, indexedPage{
			index: page.Index,
			img: ReferenceImage{
				Title:        strings.TrimSpace(page.Title),
				ImageURL:     thumb,
				ThumbnailURL: thumb,
				Source:       "wikipedia.org",
				Link:         strings.TrimSpace(page.FullURL),
			},
		})
	}

	// Simple insertion sort by search index (tiny slice <= 10)
	for i := 1; i < len(ordered); i++ {
		for j := i; j > 0 && ordered[j].index < ordered[j-1].index; j-- {
			ordered[j], ordered[j-1] = ordered[j-1], ordered[j]
		}
	}

	results := make([]ReferenceImage, 0, maxResults)
	seen := make(map[string]bool)
	for _, item := range ordered {
		if seen[item.img.ImageURL] {
			continue
		}
		seen[item.img.ImageURL] = true
		results = append(results, item.img)
		if len(results) >= maxResults {
			return results
		}
	}

	// Top up from Wikimedia Commons File namespace if Wikipedia articles returned fewer than maxResults
	if len(results) < maxResults {
		commons := searchWikimediaCommonsImages(ctx, query, maxResults-len(results), seen)
		results = append(results, commons...)
	}

	return results
}

func searchWikimediaCommonsImages(ctx context.Context, query string, limit int, seen map[string]bool) []ReferenceImage {
	if limit <= 0 {
		return nil
	}
	endpoint := fmt.Sprintf(
		"https://commons.wikimedia.org/w/api.php?action=query&generator=search&gsrnamespace=6&gsrsearch=%s&gsrlimit=%d&prop=imageinfo&iiprop=url|mime|size&iiurlwidth=640&format=json&origin=*",
		url.QueryEscape(query),
		limit*3,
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
				Index     int    `json:"index"`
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

	type indexedCommons struct {
		index int
		img   ReferenceImage
	}
	var ordered []indexedCommons
	for _, page := range parsed.Query.Pages {
		if len(page.ImageInfo) == 0 {
			continue
		}
		info := page.ImageInfo[0]
		thumb := strings.TrimSpace(info.ThumbURL)
		if !isUsableImageURL(thumb) {
			continue
		}
		if info.ThumbWidth > 0 && info.ThumbWidth < 160 {
			continue
		}
		if seen[thumb] {
			continue
		}

		// Clean "File:Some_Diagram.svg" -> "Some Diagram"
		cleanTitle := strings.TrimPrefix(strings.TrimSpace(page.Title), "File:")
		if dotIdx := strings.LastIndex(cleanTitle, "."); dotIdx > 0 {
			cleanTitle = cleanTitle[:dotIdx]
		}
		cleanTitle = strings.ReplaceAll(cleanTitle, "_", " ")

		fullURL := strings.TrimSpace(info.URL)
		if !isUsableImageURL(fullURL) {
			fullURL = thumb
		}

		ordered = append(ordered, indexedCommons{
			index: page.Index,
			img: ReferenceImage{
				Title:        cleanTitle,
				ImageURL:     fullURL,
				ThumbnailURL: thumb,
				Source:       "commons.wikimedia.org",
				Link:         strings.TrimSpace(info.DescriptionURL),
			},
		})
	}

	for i := 1; i < len(ordered); i++ {
		for j := i; j > 0 && ordered[j].index < ordered[j-1].index; j-- {
			ordered[j], ordered[j-1] = ordered[j-1], ordered[j]
		}
	}

	out := make([]ReferenceImage, 0, limit)
	for _, item := range ordered {
		if seen[item.img.ThumbnailURL] {
			continue
		}
		seen[item.img.ThumbnailURL] = true
		out = append(out, item.img)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func isUsableImageURL(raw string) bool {
	if raw == "" || !strings.HasPrefix(raw, "https://") {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, ".svg") || strings.HasPrefix(lower, "data:") {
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
