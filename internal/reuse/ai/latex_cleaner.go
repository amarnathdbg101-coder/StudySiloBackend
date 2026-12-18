package ai

import "github.com/amarnathdbg101-coder/gox/mdx"

// SanitizeLatex universally cleans raw text containing LaTeX commands,
// mathematical notation, or accidental backslashes.
func SanitizeLatex(raw string) string {
	return mdx.SanitizeLaTeX(raw)
}

// GenerateSpokenTranscript converts complex academic markdown, formulas, LaTeX commands,
// and tables into a clean, smooth, natural spoken English & Hinglish transcript.
func GenerateSpokenTranscript(text string) string {
	return mdx.GenerateSpokenTranscript(text)
}

// ExtractSpokenSummary extracts a crisp, natural 20-30 second spoken summary (1-3 sentences, max 350 chars).
func ExtractSpokenSummary(text string) string {
	return mdx.ExtractSpokenSummary(text)
}
