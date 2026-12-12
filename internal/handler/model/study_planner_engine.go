package model

import "time"

// SyllabusAudit stores each uploaded syllabus PDF/text and its AI background audit state.
type SyllabusAudit struct {
	ID                  string     `json:"id"`
	UserID              string     `json:"user_id"`
	ExamName            string     `json:"exam_name"`
	ExamDate            *time.Time `json:"exam_date,omitempty"`
	SourceFilename      string     `json:"source_filename"`
	FileSizeBytes       int64      `json:"file_size_bytes"`
	RawExtractedText    string     `json:"raw_extracted_text,omitempty"`
	AIAuditSummary      string     `json:"ai_audit_summary"`
	TotalEstimatedHours float64    `json:"total_estimated_hours"`
	Status              string     `json:"status"` // processing, ready, failed
	ProgressPct         int        `json:"progress_pct"`
	ProgressMessage     string     `json:"progress_message"`
	ErrorMessage        string     `json:"error_message,omitempty"`
	Topics              []SyllabusTopic `json:"topics,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// SyllabusTopic represents a single normalized chapter/topic extracted from the syllabus PDF.
type SyllabusTopic struct {
	ID                 string     `json:"id"`
	AuditID            string     `json:"audit_id"`
	UserID             string     `json:"user_id"`
	SortOrder          int        `json:"sort_order"`
	UnitName           string     `json:"unit_name"`
	TopicName          string     `json:"topic_name"`
	Weightage          string     `json:"weightage"` // high, medium, low
	EstimatedMarksPct  float64    `json:"estimated_marks_pct"`
	EstimatedHours     float64    `json:"estimated_hours"`
	PrerequisiteTopic  string     `json:"prerequisite_topic"`
	UserStatus         string     `json:"user_status"` // remaining, in_progress, weak, strong, done
	MasteryPct         int        `json:"mastery_pct"`
	ActualMinutesSpent int        `json:"actual_minutes_spent"`
	LastStudiedAt      *time.Time `json:"last_studied_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// PlannerQAItem stores an individual question-answer pair from the pre-timetable wizard.
type PlannerQAItem struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// PlannerPreferences stores the user's timetable customization answers permanently.
type PlannerPreferences struct {
	ID               string          `json:"id"`
	UserID           string          `json:"user_id"`
	AuditID          *string         `json:"audit_id,omitempty"`
	WeekdayHours     float64         `json:"weekday_hours"`
	WeekendHours     float64         `json:"weekend_hours"`
	PreferredWindows []string        `json:"preferred_windows"` // e.g. ["early_morning", "night_owl"]
	BlockedWindows   []string        `json:"blocked_windows"`   // e.g. ["09:00-14:00"]
	SessionMinutes   int             `json:"session_minutes"`   // 25, 50, 90
	PriorityStrategy string          `json:"priority_strategy"` // weak_high_weightage_first, fast_completion, balanced
	MockDay          string          `json:"mock_day"`          // Sunday, Saturday, None
	CustomNotes      string          `json:"custom_notes"`
	RawQA            []PlannerQAItem `json:"raw_qa"`
	IsActive         bool            `json:"is_active"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// StudyTimetableSlot represents an exact time-blocked study task in the user's calendar.
type StudyTimetableSlot struct {
	ID             string     `json:"id"`
	RoadmapID      *string    `json:"roadmap_id,omitempty"`
	AuditID        *string    `json:"audit_id,omitempty"`
	TopicID        *string    `json:"topic_id,omitempty"`
	UserID         string     `json:"user_id"`
	SlotDate       time.Time  `json:"slot_date"`
	StartTime      string     `json:"start_time"`
	EndTime        string     `json:"end_time"`
	PlannedMinutes int        `json:"planned_minutes"`
	ActualMinutes  int        `json:"actual_minutes"`
	TopicName      string     `json:"topic_name"`
	UnitName       string     `json:"unit_name"`
	FocusArea      string     `json:"focus_area"`
	Priority       string     `json:"priority"`
	Weightage      string     `json:"weightage"`
	Status         string     `json:"status"` // pending, in_progress, completed, missed, skipped, rescheduled
	QuizScorePct   *float64   `json:"quiz_score_pct,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// StudySessionLog records granular focus timer executions for future study reports and analytics.
type StudySessionLog struct {
	ID              string    `json:"id"`
	UserID          string    `json:"user_id"`
	SlotID          *string   `json:"slot_id,omitempty"`
	TopicID         *string   `json:"topic_id,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	EndedAt         time.Time `json:"ended_at"`
	DurationMinutes int       `json:"duration_minutes"`
	CompletionType  string    `json:"completion_type"` // completed, stopped_early, interrupted
	Notes           string    `json:"notes"`
	CreatedAt       time.Time `json:"created_at"`
}

// TimetableRebalanceLog audits every automatic or manual backlog reschedule event.
type TimetableRebalanceLog struct {
	ID                 string                 `json:"id"`
	UserID             string                 `json:"user_id"`
	AuditID            *string                `json:"audit_id,omitempty"`
	TriggerReason      string                 `json:"trigger_reason"`
	AffectedSlotsCount int                    `json:"affected_slots_count"`
	Details            map[string]interface{} `json:"details"`
	CreatedAt          time.Time              `json:"created_at"`
}
