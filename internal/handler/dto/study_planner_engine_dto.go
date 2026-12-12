package dto

import "goProjectStructure/internal/handler/model"

// TopicStatusUpdate represents a single topic status edit by the student after PDF audit.
type TopicStatusUpdate struct {
	TopicID    string `json:"topic_id"`
	UserStatus string `json:"user_status"` // remaining, in_progress, weak, strong, done
	MasteryPct *int   `json:"mastery_pct,omitempty"`
}

// UpdateSyllabusTopicsRequest updates one or more audited syllabus topic statuses.
type UpdateSyllabusTopicsRequest struct {
	Topics []TopicStatusUpdate `json:"topics"`
}

// SavePlannerPreferencesRequest stores the student's pre-timetable Q&A answers.
type SavePlannerPreferencesRequest struct {
	AuditID          *string               `json:"audit_id,omitempty"`
	WeekdayHours     float64               `json:"weekday_hours"`
	WeekendHours     float64               `json:"weekend_hours"`
	PreferredWindows []string              `json:"preferred_windows"`
	BlockedWindows   []string              `json:"blocked_windows"`
	SessionMinutes   int                   `json:"session_minutes"`
	PriorityStrategy string                `json:"priority_strategy"`
	MockDay          string                `json:"mock_day"`
	CustomNotes      string                `json:"custom_notes"`
	RawQA            []model.PlannerQAItem `json:"raw_qa"`
}

// GenerateTimetableRequest triggers timetable generation from an audited syllabus and saved preferences.
type GenerateTimetableRequest struct {
	AuditID   string `json:"audit_id"`
	ExamDate  string `json:"exam_date,omitempty"` // YYYY-MM-DD
	DaysAhead int    `json:"days_ahead,omitempty"`
}

// UpdateTimetableSlotRequest updates a slot's completion status, quiz score, or focus minutes.
type UpdateTimetableSlotRequest struct {
	Status         string   `json:"status"` // pending, in_progress, completed, missed, skipped
	ActualMinutes  *int     `json:"actual_minutes,omitempty"`
	QuizScorePct   *float64 `json:"quiz_score_pct,omitempty"`
	CompletionType string   `json:"completion_type,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

// RebalanceTimetableRequest re-schedules missed or low-score slots into future dates.
type RebalanceTimetableRequest struct {
	AuditID       string `json:"audit_id"`
	TriggerReason string `json:"trigger_reason,omitempty"`
}

// TimetableOverviewResponse bundles today's slots, upcoming slots, and analytics summary.
type TimetableOverviewResponse struct {
	Audit            *model.SyllabusAudit       `json:"audit,omitempty"`
	Preferences      *model.PlannerPreferences  `json:"preferences,omitempty"`
	TodaySlots       []model.StudyTimetableSlot `json:"today_slots"`
	UpcomingSlots    []model.StudyTimetableSlot `json:"upcoming_slots"`
	TotalTopics      int                        `json:"total_topics"`
	CompletedTopics  int                        `json:"completed_topics"`
	WeakTopicsCount  int                        `json:"weak_topics_count"`
	HighYieldCount   int                        `json:"high_yield_count"`
	TotalStudyMins   int                        `json:"total_study_mins"`
	CompletedSlots   int                        `json:"completed_slots"`
	PendingSlots     int                        `json:"pending_slots"`
	MissedSlotsCount int                        `json:"missed_slots_count"`
}
