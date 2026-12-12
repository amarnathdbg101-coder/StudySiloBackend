package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/sync/singleflight"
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

	serperRotatorMu  sync.Mutex
	serperRotatorKey string
	serperRotator    *KeyRotator

	serperEndpoint = "https://google.serper.dev/images"

	imageSearchSF singleflight.Group
)

// blockedImageDomains filters out watermarked stock sites, login-walled redirects, and low-value icon hosts.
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
	"lookaside.instagram.com",
	"lookaside.fbsbx.com",
	"chegg.com",
	"coursehero.com",
	"scribd.com",
}

// trustedEduDomains boosts educational & authoritative sources in Serper scoring.
var trustedEduDomains = []string{
	"geeksforgeeks.org",
	"javatpoint.com",
	"tutorialspoint.com",
	"wikimedia.org",
	"wikipedia.org",
	"britannica.com",
	"khanacademy.org",
	"ncert.nic.in",
	"byjus.com",
	"toppr.com",
	"vedantu.com",
	"sciencedirect.com",
	"w3schools.com",
	"developer.mozilla.org",
	"programiz.com",
	"techtarget.com",
	"ibm.com",
	"stanford.edu",
	"mit.edu",
}

var imageStopWords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true, "were": true,
	"what": true, "which": true, "who": true, "whom": true, "how": true, "why": true, "when": true, "where": true,
	"explain": true, "define": true, "describe": true, "tell": true, "give": true, "show": true, "write": true,
	"about": true, "for": true, "with": true, "from": true, "into": true, "of": true, "in": true, "on": true, "to": true,
	"and": true, "or": true, "me": true, "please": true, "can": true, "could": true, "you": true, "your": true,
	"detail": true, "details": true, "simple": true, "words": true, "notes": true, "note": true, "short": true,
	"overview": true, "summary": true, "does": true, "do": true, "work": true, "works": true,
	"process": true, "working": true, "mechanism": true, "concept": true, "definition": true, "meaning": true,
	"basics": true, "basic": true, "introduction": true, "intro": true, "tutorial": true,
	"example": true, "examples": true, "full": true, "complete": true, "easy": true,
	"kya": true, "hai": true, "hain": true, "hota": true, "hoti": true, "hote": true,
	"kaise": true, "kaun": true, "kab": true, "kahan": true, "samjhao": true, "samjha": true,
	"kise": true, "kehte": true, "matlab": true, "tarika": true, "bhai": true, "sir": true,
	"batao": true, "bataiye": true, "karo": true, "kare": true, "bare": true, "baare": true,
	"ke": true, "ka": true, "ki": true, "ko": true, "se": true, "mein": true, "par": true,
	"hindi": true, "hinglish": true, "english": true,
	"diagram": true, "diagrams": true, "image": true, "images": true, "photo": true, "picture": true,
}

// NormalizeImageQuery strips conversational/filler words and produces:
// - canonical: sorted space-joined core keywords (e.g. "1nf 2nf dbms normalization")
// - queryHash: SHA-256 hex digest of canonical (used as PK in ai_image_cache)
// - keywords: deduplicated sorted slice of core keywords (for GIN array overlap + Jaccard check)
func NormalizeImageQuery(raw string) (canonical string, queryHash string, keywords []string) {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, raw)

	seen := make(map[string]bool)
	for _, tok := range strings.Fields(cleaned) {
		if len(tok) < 2 || imageStopWords[tok] || seen[tok] {
			continue
		}
		seen[tok] = true
		keywords = append(keywords, tok)
	}

	if len(keywords) == 0 {
		return "", "", nil
	}

	sort.Strings(keywords)
	canonical = strings.Join(keywords, " ")
	sum := sha256.Sum256([]byte(canonical))
	queryHash = hex.EncodeToString(sum[:])
	return canonical, queryHash, keywords
}

// JaccardSimilarity computes |A ∩ B| / |A ∪ B| between two keyword slices.
// Used to guard against false cache hits on different sub-topics (requires >= 0.75).
func JaccardSimilarity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(a))
	for _, w := range a {
		setA[w] = true
	}
	intersection := 0
	unionSet := make(map[string]bool, len(a)+len(b))
	for _, w := range a {
		unionSet[w] = true
	}
	for _, w := range b {
		unionSet[w] = true
		if setA[w] {
			intersection++
		}
	}
	if len(unionSet) == 0 {
		return 0
	}
	return float64(intersection) / float64(len(unionSet))
}

// ShouldFetchReferenceImages decides with zero-LLM-latency whether a chat question
// benefits from an educational reference image row.
func ShouldFetchReferenceImages(question string) bool {
	return ShouldFetchReferenceImagesWithContext(question, false)
}

// ShouldFetchReferenceImagesWithContext decides whether a chat turn should be
// evaluated for reference images. When hasHistory is true, follow-up phrases
// like "next concept" or "explain more" are allowed through so the AI can
// resolve the actual topic from conversation history and its response.
func ShouldFetchReferenceImagesWithContext(question string, hasHistory bool) bool {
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

	// Skip vague follow-up prompts only when there is no conversation history
	if !hasHistory {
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

	// Skip pure code-generation / debugging / math-solving / essay prompts unless visuals are requested
	wantsVisual := strings.Contains(lower, "image") ||
		strings.Contains(lower, "photo") ||
		strings.Contains(lower, "picture") ||
		strings.Contains(lower, "diagram") ||
		strings.Contains(lower, "architecture") ||
		strings.Contains(lower, "structure") ||
		strings.Contains(lower, "anatomy")

	if !wantsVisual {
		nonVisualPrefixes := []string{
			"fix this code", "debug this", "translate ", "rewrite ",
			"write a program", "write code", "write a code", "write a function",
			"solve ", "calculate ", "evaluate ", "simplify ", "factorize ",
			"differentiate ", "integrate ", "find the value of", "prove that ",
			"write an essay", "write a letter", "create mcq", "generate quiz",
		}
		for _, p := range nonVisualPrefixes {
			if strings.HasPrefix(lower, p) {
				return false
			}
		}
		if strings.Contains(lower, "program to ") ||
			strings.Contains(lower, "code in python") ||
			strings.Contains(lower, "code in java") ||
			strings.Contains(lower, "code in c++") ||
			strings.Contains(lower, "sql query") {
			return false
		}
	}

	return true
}

// technicalDiagramTerms are short acronyms/concepts that benefit from appending "diagram"
// when searching Google Images via Serper.dev.
var technicalDiagramTerms = map[string]bool{
	"dbms": true, "rdbms": true, "osi": true, "tcp": true, "udp": true,
	"http": true, "https": true, "dns": true, "sql": true, "api": true,
	"cpu": true, "ram": true, "rom": true, "alu": true, "uml": true,
	"bst": true, "avl": true, "dfa": true, "nfa": true, "fsm": true,
	"er": true, "mvc": true, "rest": true, "os": true, "ip": true,
}

// BuildImageSearchQuery constructs a clean educational image search query
// from the canonical concept and raw question. Returns "" if no concrete concept exists.
func BuildImageSearchQuery(canonicalConcept, rawQuestion string) string {
	concept := strings.TrimSpace(canonicalConcept)
	if concept == "" || strings.EqualFold(concept, "General Concept") {
		return ""
	}
	if len(concept) > 80 {
		concept = strings.TrimSpace(concept[:80])
	}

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

// SanitizeAIImageQuery cleans an AI-generated Google Image search query and
// rejects "NONE" or vague meta-phrases (like "next concept", "explain more")
// so raw follow-up text never leaks into image search.
func SanitizeAIImageQuery(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	// Take only the first non-empty line
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			trimmed = line
			break
		}
	}

	// Strip common prefixes or markdown/quote wrappers
	trimmed = strings.Trim(trimmed, "\"'`*._- ")
	lowerPrefix := strings.ToLower(trimmed)
	for _, p := range []string{"query:", "search query:", "image query:"} {
		if strings.HasPrefix(lowerPrefix, p) {
			trimmed = strings.TrimSpace(trimmed[len(p):])
			trimmed = strings.Trim(trimmed, "\"'` ")
			break
		}
	}
	trimmed = strings.TrimRight(trimmed, ".!?,;:")
	trimmed = strings.TrimSpace(trimmed)

	if trimmed == "" {
		return ""
	}

	lower := strings.ToLower(trimmed)
	if lower == "none" || strings.HasPrefix(lower, "none ") || strings.HasPrefix(lower, "none(") ||
		lower == "n/a" || lower == "na" || lower == "null" || lower == "no image" ||
		lower == "general concept" {
		return ""
	}

	// Reject vague meta-phrases that should never be sent to Google Images
	blockedMeta := []string{
		"next concept", "next topic", "previous concept", "previous topic",
		"next", "next one", "explain more", "tell me more", "aur batao",
		"give example", "example", "summary", "summarize", "samjhao",
	}
	for _, meta := range blockedMeta {
		if lower == meta || lower == meta+" diagram" || lower == meta+" image" {
			return ""
		}
	}

	if len(trimmed) > 80 {
		cut := strings.LastIndex(trimmed[:80], " ")
		if cut > 20 {
			trimmed = strings.TrimSpace(trimmed[:cut])
		} else {
			trimmed = strings.TrimSpace(trimmed[:80])
		}
	}
	return trimmed
}

func getSerperRotator(keys []string) *KeyRotator {
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	joined := strings.Join(clean, ",")

	serperRotatorMu.Lock()
	defer serperRotatorMu.Unlock()

	if serperRotator == nil || serperRotatorKey != joined {
		serperRotator = NewKeyRotator(clean)
		serperRotatorKey = joined
	}
	return serperRotator
}

// SearchReferenceImages fetches accurate Google Image results via Serper.dev
// with L1 in-memory 24h TTL cache, singleflight deduplication, relevance scoring,
// and automatic multi-key rotation/failover when a key's quota is exhausted.
func SearchReferenceImages(ctx context.Context, query string, serperKeys []string, maxResults int) []ReferenceImage {
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" || strings.EqualFold(cleanQuery, "General Concept") {
		return nil
	}
	rotator := getSerperRotator(serperKeys)
	if !rotator.HasKeys() {
		return nil
	}
	if maxResults <= 0 {
		maxResults = 5
	}

	_, _, keywords := NormalizeImageQuery(cleanQuery)
	cacheKey := strings.ToLower(cleanQuery)
	if cached, ok := getCachedImages(cacheKey); ok {
		if len(cached) > maxResults {
			return cached[:maxResults]
		}
		return cached
	}

	// Singleflight prevents duplicate Serper API token usage when concurrent requests ask the same query
	res, _, _ := imageSearchSF.Do(cacheKey, func() (any, error) {
		if cached, ok := getCachedImages(cacheKey); ok {
			return cached, nil
		}

		attempts := rotator.KeyCount()
		for i := 0; i < attempts; i++ {
			key, err := rotator.GetNextKey()
			if key == "" {
				break
			}
			// If all keys are in cooldown, still allow one best-effort try on earliest recovering key
			_ = err

			searchCtx, cancel := context.WithTimeout(ctx, imageHTTPTimeout)
			raw, statusCode := searchSerperImages(searchCtx, cleanQuery, key, maxResults*2)
			cancel()

			if statusCode == http.StatusOK {
				rotator.MarkSuccess(key)
				scored := scoreAndFilterSerperImages(raw, keywords, maxResults)
				if len(scored) > 0 {
					setCachedImages(cacheKey, scored)
				}
				return scored, nil
			}

			// Quota exhausted / expired / invalid key -> 24h cooldown; temporary 429 -> 60s cooldown
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode == http.StatusBadRequest {
				rotator.MarkRateLimited(key, 24*time.Hour)
			} else if statusCode == http.StatusTooManyRequests {
				rotator.MarkRateLimited(key, 60*time.Second)
			} else {
				rotator.MarkRateLimited(key, 30*time.Second)
			}
		}
		return []ReferenceImage(nil), nil
	})

	if imgs, ok := res.([]ReferenceImage); ok {
		if len(imgs) > maxResults {
			return imgs[:maxResults]
		}
		return imgs
	}
	return nil
}

func scoreAndFilterSerperImages(images []ReferenceImage, keywords []string, maxResults int) []ReferenceImage {
	if len(images) == 0 {
		return nil
	}

	type scoredImg struct {
		img   ReferenceImage
		score int
	}
	scored := make([]scoredImg, 0, len(images))
	hasPositive := false

	for _, img := range images {
		score := 0
		haystack := strings.ToLower(img.Title + " " + img.ImageURL + " " + img.Link)
		for _, kw := range keywords {
			if strings.Contains(haystack, kw) {
				score += 2
			}
		}
		srcLower := strings.ToLower(img.Source + " " + img.Link)
		for _, edu := range trustedEduDomains {
			if strings.Contains(srcLower, edu) {
				score += 2
				break
			}
		}
		if score > 0 {
			hasPositive = true
		}
		scored = append(scored, scoredImg{img: img, score: score})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})

	out := make([]ReferenceImage, 0, maxResults)
	for _, s := range scored {
		// If at least one image matched topic keywords/trusted domains, drop zero-score noise
		if hasPositive && s.score == 0 {
			continue
		}
		out = append(out, s.img)
		if len(out) >= maxResults {
			break
		}
	}
	return out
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

func searchSerperImages(ctx context.Context, query, apiKey string, maxResults int) ([]ReferenceImage, int) {
	reqBody, err := json.Marshal(map[string]any{
		"q":    query,
		"num":  maxResults,
		"safe": "active",
	})
	if err != nil {
		return nil, 0
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serperEndpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, 0
	}
	req.Header.Set("X-API-KEY", apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := imageSearchHTTPClient.Do(req)
	if err != nil {
		return nil, 0
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, resp.StatusCode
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
		return nil, resp.StatusCode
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

		if !isUsableImageURL(thumbURL) || thumbURL == imgURL {
			thumbURL = ""
		}

		title := strings.TrimSpace(item.Title)
		if len(title) > 80 {
			title = strings.TrimSpace(title[:77]) + "..."
		}

		source := strings.TrimSpace(item.Source)
		if source == "" {
			source = extractDomain(item.Link)
			if source == "" {
				source = extractDomain(imgURL)
			}
		}

		results = append(results, ReferenceImage{
			Title:        title,
			ImageURL:     imgURL,
			ThumbnailURL: thumbURL,
			Source:       source,
			Link:         strings.TrimSpace(item.Link),
		})
		if len(results) >= maxResults {
			break
		}
	}

	return results, resp.StatusCode
}

func isUsableImageURL(raw string) bool {
	if raw == "" || !strings.HasPrefix(strings.ToLower(raw), "https://") {
		return false
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.Host == "" {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "data:") {
		return false
	}
	pathOnly := lower
	if qIdx := strings.Index(pathOnly, "?"); qIdx != -1 {
		pathOnly = pathOnly[:qIdx]
	}
	for _, badExt := range []string{".svg", ".pdf", ".ico", ".tiff", ".tif", ".eps", ".ai"} {
		if strings.HasSuffix(pathOnly, badExt) {
			return false
		}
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
