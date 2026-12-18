package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/cachex"
	"github.com/amarnathdbg101-coder/gox/concx"
)

// QuizWebSnippet represents a real-world educational/PYQ snippet retrieved from the web.
type QuizWebSnippet struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Domain  string `json:"domain"`
}

const (
	quizWebCacheTTL     = 30 * time.Minute
	quizWebCacheMaxSize = 200
)

var (
	serperWebEndpoint = "https://google.serper.dev/search"
	quizWebCache      = cachex.New[string, []QuizWebSnippet](
		cachex.WithMaxEntries[string, []QuizWebSnippet](quizWebCacheMaxSize),
		cachex.WithDefaultTTL[string, []QuizWebSnippet](quizWebCacheTTL),
	)
	errEmptyQuizWebSearch = errors.New("empty quiz web search result")
)

// SearchQuizWebSources searches the internet via Serper.dev for real PYQs,
// practice problems, and authoritative educational snippets on the given topic.
func SearchQuizWebSources(
	ctx context.Context,
	topic, examPreset, testType string,
	serperKeys []string,
	maxSources int,
) []QuizWebSnippet {
	cleanTopic := strings.TrimSpace(topic)
	if cleanTopic == "" {
		return nil
	}
	rotator := getSerperRotator(serperKeys)
	if !rotator.HasKeys() {
		return nil
	}
	if maxSources <= 0 {
		maxSources = 8
	}

	cacheKey := strings.ToLower(fmt.Sprintf("%s|%s|%s", cleanTopic, strings.TrimSpace(examPreset), strings.TrimSpace(testType)))
	deduped, err := quizWebCache.GetOrLoad(ctx, cacheKey, quizWebCacheTTL, func(loadCtx context.Context) ([]QuizWebSnippet, error) {
		queries := buildQuizWebQueries(cleanTopic, examPreset, testType)
		batches, _ := concx.Map(loadCtx, queries, len(queries), func(qCtx context.Context, searchQ string) ([]QuizWebSnippet, error) {
			return fetchSerperWebSnippets(qCtx, searchQ, rotator, 6), nil
		})

		// Deduplicate by URL and keep up to maxSources
		seenURL := make(map[string]bool)
		out := make([]QuizWebSnippet, 0, maxSources)
		for _, batch := range batches {
			for _, s := range batch {
				if s.URL == "" || seenURL[s.URL] {
					continue
				}
				seenURL[s.URL] = true
				out = append(out, s)
				if len(out) >= maxSources {
					return out, nil
				}
			}
		}
		if len(out) == 0 {
			return nil, errEmptyQuizWebSearch
		}
		return out, nil
	})
	if err != nil {
		return nil
	}
	if len(deduped) > maxSources {
		return deduped[:maxSources]
	}
	return deduped
}

func buildQuizWebQueries(topic, examPreset, testType string) []string {
	preset := strings.TrimSpace(examPreset)
	qTypeLabel := "MCQ practice questions with answers"
	switch strings.ToLower(strings.TrimSpace(testType)) {
	case "subjective":
		qTypeLabel = "important descriptive questions answers"
	case "assertion_reason":
		qTypeLabel = "assertion reason questions answers"
	case "true_false":
		qTypeLabel = "true false conceptual questions"
	}

	q1 := fmt.Sprintf("%s %s", topic, qTypeLabel)
	if preset != "" && !strings.EqualFold(preset, "general") {
		q1 = fmt.Sprintf("%s %s %s", topic, preset, qTypeLabel)
	}
	q2 := fmt.Sprintf("%s previous year questions PYQ solutions", topic)
	return []string{q1, q2}
}

func fetchSerperWebSnippets(ctx context.Context, query string, rotator *KeyRotator, num int) []QuizWebSnippet {
	attempts := rotator.KeyCount()
	for i := 0; i < attempts; i++ {
		key, _ := rotator.GetNextKey()
		if key == "" {
			break
		}

		reqBody, err := json.Marshal(map[string]any{
			"q":   query,
			"num": num,
		})
		if err != nil {
			return nil
		}

		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, serperWebEndpoint, bytes.NewReader(reqBody))
		if err != nil {
			cancel()
			return nil
		}
		req.Header.Set("X-API-KEY", key)
		req.Header.Set("Content-Type", "application/json")

		resp, err := imageSearchHTTPClient.Do(req)
		if err != nil {
			cancel()
			rotator.MarkRateLimited(key, 30*time.Second)
			continue
		}

		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		cancel()

		if resp.StatusCode == http.StatusOK && readErr == nil {
			rotator.MarkSuccess(key)
			return parseSerperWebResponse(bodyBytes)
		}

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest {
			rotator.MarkRateLimited(key, 24*time.Hour)
		} else if resp.StatusCode == http.StatusTooManyRequests {
			rotator.MarkRateLimited(key, 60*time.Second)
		} else {
			rotator.MarkRateLimited(key, 30*time.Second)
		}
	}
	return nil
}

func parseSerperWebResponse(body []byte) []QuizWebSnippet {
	var parsed struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic"`
		PeopleAlsoAsk []struct {
			Question string `json:"question"`
			Snippet  string `json:"snippet"`
			Link     string `json:"link"`
			Title    string `json:"title"`
		} `json:"peopleAlsoAsk"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	out := make([]QuizWebSnippet, 0, len(parsed.Organic)+len(parsed.PeopleAlsoAsk))
	for _, item := range parsed.Organic {
		snip := strings.TrimSpace(item.Snippet)
		link := strings.TrimSpace(item.Link)
		if snip == "" || link == "" {
			continue
		}
		out = append(out, QuizWebSnippet{
			Title:   strings.TrimSpace(item.Title),
			URL:     link,
			Snippet: snip,
			Domain:  extractDomain(link),
		})
	}
	for _, paa := range parsed.PeopleAlsoAsk {
		q := strings.TrimSpace(paa.Question)
		snip := strings.TrimSpace(paa.Snippet)
		if q == "" && snip == "" {
			continue
		}
		out = append(out, QuizWebSnippet{
			Title:   q,
			URL:     strings.TrimSpace(paa.Link),
			Snippet: snip,
			Domain:  extractDomain(paa.Link),
		})
	}
	return out
}
