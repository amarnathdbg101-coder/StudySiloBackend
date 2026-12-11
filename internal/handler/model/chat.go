package model

import (
	"time"
)

// ReferenceImage represents a persisted web reference image attached to a chat message.
type ReferenceImage struct {
	Title        string `json:"title"`
	ImageURL     string `json:"image_url"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
	Source       string `json:"source,omitempty"`
	Link         string `json:"link,omitempty"`
}

// ChatMessage represents a message exchanged with the AI Tutor.
type ChatMessage struct {
	ID              string           `json:"id" db:"id"`
	UserID          string           `json:"user_id" db:"user_id"`
	ScopeType       string           `json:"scope_type" db:"scope_type"`
	ScopeID         string           `json:"scope_id" db:"scope_id"`
	Role            string           `json:"role" db:"role"` // "user" or "assistant"
	Content         string           `json:"content" db:"content"`
	ImageURL        string           `json:"image_url,omitempty" db:"image_url"`
	AudioURL        string           `json:"audio_url,omitempty" db:"audio_url"`
	ReferenceImages []ReferenceImage `json:"reference_images,omitempty" db:"reference_images"`
	CreatedAt       time.Time        `json:"created_at" db:"created_at"`
}

// ChatSession represents an AI conversation thread (like ChatGPT chat history).
type ChatSession struct {
	ID           string    `json:"id" db:"id"`
	UserID       string    `json:"user_id" db:"user_id"`
	Title        string    `json:"title" db:"title"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
	MessageCount int       `json:"message_count,omitempty" db:"message_count"`
	LastMessage  string    `json:"last_message,omitempty" db:"last_message"`
}
