package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"goProjectStructure/internal/handler/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// StudyPlannerEngineRepository manages persistent PostgreSQL storage for PDF audits, topics,
// Q&A preferences, time-blocked slots, focus session logs, and rebalance audit history.
type StudyPlannerEngineRepository interface {
	CreateAudit(ctx context.Context, audit *model.SyllabusAudit) error
	UpdateAuditProgress(ctx context.Context, auditID string, pct int, msg string) error
	CompleteAudit(ctx context.Context, auditID, rawText, summary string, totalHours float64, topics []model.SyllabusTopic) error
	FailAudit(ctx context.Context, auditID, errMsg string) error
	GetAuditByID(ctx context.Context, auditID, userID string) (*model.SyllabusAudit, error)
	GetLatestAuditByUser(ctx context.Context, userID string) (*model.SyllabusAudit, error)
	UpdateTopicStatuses(ctx context.Context, auditID, userID string, updates []struct {
		TopicID    string
		UserStatus string
		MasteryPct *int
	}) error

	SavePreferences(ctx context.Context, pref *model.PlannerPreferences) error
	GetActivePreferences(ctx context.Context, userID string) (*model.PlannerPreferences, error)

	ReplaceFutureSlots(ctx context.Context, userID, auditID string, fromDate time.Time, slots []model.StudyTimetableSlot) error
	ListSlotsByUser(ctx context.Context, userID string, fromDate, toDate time.Time) ([]model.StudyTimetableSlot, error)
	GetSlotByID(ctx context.Context, slotID, userID string) (*model.StudyTimetableSlot, error)
	UpdateSlotExecution(ctx context.Context, slot *model.StudyTimetableSlot, logEntry *model.StudySessionLog) error
	ListBacklogSlots(ctx context.Context, userID, auditID string, beforeOrOn time.Time) ([]model.StudyTimetableSlot, error)
	MarkBacklogSlotsRescheduled(ctx context.Context, userID, auditID string, beforeOrOn time.Time) (int, error)
	InsertRebalanceLog(ctx context.Context, logEntry *model.TimetableRebalanceLog) error
}

type studyPlannerEngineRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

// NewStudyPlannerEngineRepo creates a PostgreSQL-backed StudyPlannerEngineRepository.
func NewStudyPlannerEngineRepo(db *pgxpool.Pool, logger *zap.Logger) StudyPlannerEngineRepository {
	return &studyPlannerEngineRepo{db: db, logger: logger}
}

func (r *studyPlannerEngineRepo) CreateAudit(ctx context.Context, audit *model.SyllabusAudit) error {
	query := `
		INSERT INTO syllabus_audits (
			user_id, exam_name, exam_date, source_filename, file_size_bytes,
			status, progress_pct, progress_message, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`
	return r.db.QueryRow(ctx, query,
		audit.UserID, audit.ExamName, audit.ExamDate, audit.SourceFilename, audit.FileSizeBytes,
		audit.Status, audit.ProgressPct, audit.ProgressMessage,
	).Scan(&audit.ID, &audit.CreatedAt, &audit.UpdatedAt)
}

func (r *studyPlannerEngineRepo) UpdateAuditProgress(ctx context.Context, auditID string, pct int, msg string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE syllabus_audits SET progress_pct = $2, progress_message = $3, updated_at = NOW() WHERE id = $1`,
		auditID, pct, msg,
	)
	return err
}

func (r *studyPlannerEngineRepo) CompleteAudit(ctx context.Context, auditID, rawText, summary string, totalHours float64, topics []model.SyllabusTopic) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		UPDATE syllabus_audits
		SET raw_extracted_text = $2,
		    ai_audit_summary = $3,
		    total_estimated_hours = $4,
		    status = 'ready',
		    progress_pct = 100,
		    progress_message = 'Syllabus deep audit complete!',
		    updated_at = NOW()
		WHERE id = $1
	`, auditID, rawText, summary, totalHours)
	if err != nil {
		return fmt.Errorf("failed to finalize audit: %w", err)
	}

	_, err = tx.Exec(ctx, `DELETE FROM syllabus_topics WHERE audit_id = $1`, auditID)
	if err != nil {
		return fmt.Errorf("failed to clear old topics: %w", err)
	}

	insertTopic := `
		INSERT INTO syllabus_topics (
			audit_id, user_id, sort_order, unit_name, topic_name, weightage,
			estimated_marks_pct, estimated_hours, prerequisite_topic,
			user_status, mastery_pct, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW(), NOW())
	`
	for i, t := range topics {
		_, err = tx.Exec(ctx, insertTopic,
			auditID, t.UserID, i+1, t.UnitName, t.TopicName, t.Weightage,
			t.EstimatedMarksPct, t.EstimatedHours, t.PrerequisiteTopic,
			t.UserStatus, t.MasteryPct,
		)
		if err != nil {
			return fmt.Errorf("failed to insert topic %q: %w", t.TopicName, err)
		}
	}

	return tx.Commit(ctx)
}

func (r *studyPlannerEngineRepo) FailAudit(ctx context.Context, auditID, errMsg string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE syllabus_audits
		SET status = 'failed', error_message = $2, progress_message = 'Audit failed', updated_at = NOW()
		WHERE id = $1
	`, auditID, errMsg)
	return err
}

func (r *studyPlannerEngineRepo) GetAuditByID(ctx context.Context, auditID, userID string) (*model.SyllabusAudit, error) {
	query := `
		SELECT id, user_id, exam_name, exam_date, source_filename, file_size_bytes,
		       ai_audit_summary, total_estimated_hours, status, progress_pct,
		       progress_message, error_message, created_at, updated_at
		FROM syllabus_audits
		WHERE id = $1 AND user_id = $2
	`
	var a model.SyllabusAudit
	err := r.db.QueryRow(ctx, query, auditID, userID).Scan(
		&a.ID, &a.UserID, &a.ExamName, &a.ExamDate, &a.SourceFilename, &a.FileSizeBytes,
		&a.AIAuditSummary, &a.TotalEstimatedHours, &a.Status, &a.ProgressPct,
		&a.ProgressMessage, &a.ErrorMessage, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("syllabus audit not found")
		}
		return nil, err
	}

	topics, err := r.listTopicsByAudit(ctx, a.ID)
	if err == nil {
		a.Topics = topics
	}
	return &a, nil
}

func (r *studyPlannerEngineRepo) GetLatestAuditByUser(ctx context.Context, userID string) (*model.SyllabusAudit, error) {
	query := `
		SELECT id, user_id, exam_name, exam_date, source_filename, file_size_bytes,
		       ai_audit_summary, total_estimated_hours, status, progress_pct,
		       progress_message, error_message, created_at, updated_at
		FROM syllabus_audits
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 1
	`
	var a model.SyllabusAudit
	err := r.db.QueryRow(ctx, query, userID).Scan(
		&a.ID, &a.UserID, &a.ExamName, &a.ExamDate, &a.SourceFilename, &a.FileSizeBytes,
		&a.AIAuditSummary, &a.TotalEstimatedHours, &a.Status, &a.ProgressPct,
		&a.ProgressMessage, &a.ErrorMessage, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	topics, err := r.listTopicsByAudit(ctx, a.ID)
	if err == nil {
		a.Topics = topics
	}
	return &a, nil
}

func (r *studyPlannerEngineRepo) listTopicsByAudit(ctx context.Context, auditID string) ([]model.SyllabusTopic, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, audit_id, user_id, sort_order, unit_name, topic_name, weightage,
		       estimated_marks_pct, estimated_hours, prerequisite_topic, user_status,
		       mastery_pct, actual_minutes_spent, last_studied_at, created_at, updated_at
		FROM syllabus_topics
		WHERE audit_id = $1
		ORDER BY sort_order ASC
	`, auditID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.SyllabusTopic
	for rows.Next() {
		var t model.SyllabusTopic
		if err := rows.Scan(
			&t.ID, &t.AuditID, &t.UserID, &t.SortOrder, &t.UnitName, &t.TopicName, &t.Weightage,
			&t.EstimatedMarksPct, &t.EstimatedHours, &t.PrerequisiteTopic, &t.UserStatus,
			&t.MasteryPct, &t.ActualMinutesSpent, &t.LastStudiedAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (r *studyPlannerEngineRepo) UpdateTopicStatuses(ctx context.Context, auditID, userID string, updates []struct {
	TopicID    string
	UserStatus string
	MasteryPct *int
}) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, u := range updates {
		if u.MasteryPct != nil {
			_, err = tx.Exec(ctx, `
				UPDATE syllabus_topics
				SET user_status = $1, mastery_pct = $2, updated_at = NOW()
				WHERE id = $3 AND audit_id = $4 AND user_id = $5
			`, u.UserStatus, *u.MasteryPct, u.TopicID, auditID, userID)
		} else {
			_, err = tx.Exec(ctx, `
				UPDATE syllabus_topics
				SET user_status = $1, updated_at = NOW()
				WHERE id = $2 AND audit_id = $3 AND user_id = $4
			`, u.UserStatus, u.TopicID, auditID, userID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *studyPlannerEngineRepo) SavePreferences(ctx context.Context, pref *model.PlannerPreferences) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `UPDATE planner_preferences SET is_active = FALSE WHERE user_id = $1`, pref.UserID)
	if err != nil {
		return err
	}

	prefWinJSON, _ := json.Marshal(pref.PreferredWindows)
	blockWinJSON, _ := json.Marshal(pref.BlockedWindows)
	rawQAJSON, _ := json.Marshal(pref.RawQA)

	query := `
		INSERT INTO planner_preferences (
			user_id, audit_id, weekday_hours, weekend_hours,
			preferred_windows, blocked_windows, session_minutes,
			priority_strategy, mock_day, custom_notes, raw_qa_json,
			is_active, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8, $9, $10, $11::jsonb, TRUE, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`
	err = tx.QueryRow(ctx, query,
		pref.UserID, pref.AuditID, pref.WeekdayHours, pref.WeekendHours,
		string(prefWinJSON), string(blockWinJSON), pref.SessionMinutes,
		pref.PriorityStrategy, pref.MockDay, pref.CustomNotes, string(rawQAJSON),
	).Scan(&pref.ID, &pref.CreatedAt, &pref.UpdatedAt)
	if err != nil {
		return fmt.Errorf("failed to save preferences: %w", err)
	}
	pref.IsActive = true
	return tx.Commit(ctx)
}

func (r *studyPlannerEngineRepo) GetActivePreferences(ctx context.Context, userID string) (*model.PlannerPreferences, error) {
	query := `
		SELECT id, user_id, audit_id, weekday_hours, weekend_hours,
		       preferred_windows, blocked_windows, session_minutes,
		       priority_strategy, mock_day, custom_notes, raw_qa_json,
		       is_active, created_at, updated_at
		FROM planner_preferences
		WHERE user_id = $1 AND is_active = TRUE
		ORDER BY created_at DESC
		LIMIT 1
	`
	var p model.PlannerPreferences
	var prefRaw, blockRaw, qaRaw []byte
	err := r.db.QueryRow(ctx, query, userID).Scan(
		&p.ID, &p.UserID, &p.AuditID, &p.WeekdayHours, &p.WeekendHours,
		&prefRaw, &blockRaw, &p.SessionMinutes,
		&p.PriorityStrategy, &p.MockDay, &p.CustomNotes, &qaRaw,
		&p.IsActive, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	_ = json.Unmarshal(prefRaw, &p.PreferredWindows)
	_ = json.Unmarshal(blockRaw, &p.BlockedWindows)
	_ = json.Unmarshal(qaRaw, &p.RawQA)
	return &p, nil
}

func (r *studyPlannerEngineRepo) ReplaceFutureSlots(ctx context.Context, userID, auditID string, fromDate time.Time, slots []model.StudyTimetableSlot) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Preserve completed history; replace only pending/rescheduled future slots
	_, err = tx.Exec(ctx, `
		DELETE FROM study_timetable_slots
		WHERE user_id = $1 AND slot_date >= $2::date AND status IN ('pending', 'rescheduled')
	`, userID, fromDate.Format("2006-01-02"))
	if err != nil {
		return fmt.Errorf("failed to clear future pending slots: %w", err)
	}

	insertSQL := `
		INSERT INTO study_timetable_slots (
			roadmap_id, audit_id, topic_id, user_id, slot_date, start_time, end_time,
			planned_minutes, actual_minutes, topic_name, unit_name, focus_area,
			priority, weightage, status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5::date, $6, $7, $8, 0, $9, $10, $11, $12, $13, 'pending', NOW(), NOW())
		RETURNING id
	`
	for i := range slots {
		s := &slots[i]
		if err := tx.QueryRow(ctx, insertSQL,
			s.RoadmapID, auditID, s.TopicID, userID, s.SlotDate.Format("2006-01-02"),
			s.StartTime, s.EndTime, s.PlannedMinutes, s.TopicName, s.UnitName,
			s.FocusArea, s.Priority, s.Weightage,
		).Scan(&s.ID); err != nil {
			return fmt.Errorf("failed to insert timetable slot: %w", err)
		}
	}

	return tx.Commit(ctx)
}

func (r *studyPlannerEngineRepo) ListSlotsByUser(ctx context.Context, userID string, fromDate, toDate time.Time) ([]model.StudyTimetableSlot, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, roadmap_id, audit_id, topic_id, user_id, slot_date, start_time, end_time,
		       planned_minutes, actual_minutes, topic_name, unit_name, focus_area,
		       priority, weightage, status, quiz_score_pct, completed_at, created_at, updated_at
		FROM study_timetable_slots
		WHERE user_id = $1 AND slot_date >= $2::date AND slot_date <= $3::date
		ORDER BY slot_date ASC, start_time ASC
	`, userID, fromDate.Format("2006-01-02"), toDate.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.StudyTimetableSlot
	for rows.Next() {
		var s model.StudyTimetableSlot
		if err := rows.Scan(
			&s.ID, &s.RoadmapID, &s.AuditID, &s.TopicID, &s.UserID, &s.SlotDate,
			&s.StartTime, &s.EndTime, &s.PlannedMinutes, &s.ActualMinutes,
			&s.TopicName, &s.UnitName, &s.FocusArea, &s.Priority, &s.Weightage,
			&s.Status, &s.QuizScorePct, &s.CompletedAt, &s.CreatedAt, &s.UpdatedAt,
		); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (r *studyPlannerEngineRepo) GetSlotByID(ctx context.Context, slotID, userID string) (*model.StudyTimetableSlot, error) {
	var s model.StudyTimetableSlot
	err := r.db.QueryRow(ctx, `
		SELECT id, roadmap_id, audit_id, topic_id, user_id, slot_date, start_time, end_time,
		       planned_minutes, actual_minutes, topic_name, unit_name, focus_area,
		       priority, weightage, status, quiz_score_pct, completed_at, created_at, updated_at
		FROM study_timetable_slots
		WHERE id = $1 AND user_id = $2
	`, slotID, userID).Scan(
		&s.ID, &s.RoadmapID, &s.AuditID, &s.TopicID, &s.UserID, &s.SlotDate,
		&s.StartTime, &s.EndTime, &s.PlannedMinutes, &s.ActualMinutes,
		&s.TopicName, &s.UnitName, &s.FocusArea, &s.Priority, &s.Weightage,
		&s.Status, &s.QuizScorePct, &s.CompletedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *studyPlannerEngineRepo) UpdateSlotExecution(ctx context.Context, slot *model.StudyTimetableSlot, logEntry *model.StudySessionLog) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		UPDATE study_timetable_slots
		SET status = $1, actual_minutes = $2, quiz_score_pct = $3, completed_at = $4, updated_at = NOW()
		WHERE id = $5 AND user_id = $6
	`, slot.Status, slot.ActualMinutes, slot.QuizScorePct, slot.CompletedAt, slot.ID, slot.UserID)
	if err != nil {
		return err
	}

	if slot.TopicID != nil && *slot.TopicID != "" {
		addedMins := 0
		if logEntry != nil && logEntry.DurationMinutes > 0 {
			addedMins = logEntry.DurationMinutes
		}
		if slot.Status == "completed" {
			_, err = tx.Exec(ctx, `
				UPDATE syllabus_topics
				SET actual_minutes_spent = actual_minutes_spent + $1,
				    last_studied_at = NOW(),
				    user_status = CASE WHEN user_status = 'remaining' THEN 'in_progress' ELSE user_status END,
				    updated_at = NOW()
				WHERE id = $2 AND user_id = $3
			`, addedMins, *slot.TopicID, slot.UserID)
		} else if addedMins > 0 {
			_, err = tx.Exec(ctx, `
				UPDATE syllabus_topics
				SET actual_minutes_spent = actual_minutes_spent + $1, last_studied_at = NOW(), updated_at = NOW()
				WHERE id = $2 AND user_id = $3
			`, addedMins, *slot.TopicID, slot.UserID)
		}
		if err != nil {
			return err
		}
	}

	if logEntry != nil && logEntry.DurationMinutes > 0 {
		_, err = tx.Exec(ctx, `
			INSERT INTO study_session_logs (
				user_id, slot_id, topic_id, started_at, ended_at,
				duration_minutes, completion_type, notes, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
		`, logEntry.UserID, logEntry.SlotID, logEntry.TopicID, logEntry.StartedAt,
			logEntry.EndedAt, logEntry.DurationMinutes, logEntry.CompletionType, logEntry.Notes)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (r *studyPlannerEngineRepo) ListBacklogSlots(ctx context.Context, userID, auditID string, beforeOrOn time.Time) ([]model.StudyTimetableSlot, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, roadmap_id, audit_id, topic_id, user_id, slot_date, start_time, end_time,
		       planned_minutes, actual_minutes, topic_name, unit_name, focus_area,
		       priority, weightage, status, quiz_score_pct, completed_at, created_at, updated_at
		FROM study_timetable_slots
		WHERE user_id = $1 AND ($2 = '' OR audit_id::text = $2)
		  AND ((slot_date < $3::date AND status = 'pending') OR status = 'missed' OR (quiz_score_pct IS NOT NULL AND quiz_score_pct < 50))
		ORDER BY slot_date ASC
	`, userID, auditID, beforeOrOn.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.StudyTimetableSlot
	for rows.Next() {
		var s model.StudyTimetableSlot
		if err := rows.Scan(
			&s.ID, &s.RoadmapID, &s.AuditID, &s.TopicID, &s.UserID, &s.SlotDate,
			&s.StartTime, &s.EndTime, &s.PlannedMinutes, &s.ActualMinutes,
			&s.TopicName, &s.UnitName, &s.FocusArea, &s.Priority, &s.Weightage,
			&s.Status, &s.QuizScorePct, &s.CompletedAt, &s.CreatedAt, &s.UpdatedAt,
		); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (r *studyPlannerEngineRepo) MarkBacklogSlotsRescheduled(ctx context.Context, userID, auditID string, beforeOrOn time.Time) (int, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE study_timetable_slots
		SET status = 'rescheduled', updated_at = NOW()
		WHERE user_id = $1 AND ($2 = '' OR audit_id::text = $2)
		  AND ((slot_date < $3::date AND status = 'pending') OR status = 'missed')
	`, userID, auditID, beforeOrOn.Format("2006-01-02"))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (r *studyPlannerEngineRepo) InsertRebalanceLog(ctx context.Context, logEntry *model.TimetableRebalanceLog) error {
	detailsJSON, _ := json.Marshal(logEntry.Details)
	return r.db.QueryRow(ctx, `
		INSERT INTO timetable_rebalance_logs (
			user_id, audit_id, trigger_reason, affected_slots_count, details_json, created_at
		) VALUES ($1, $2, $3, $4, $5::jsonb, NOW())
		RETURNING id, created_at
	`, logEntry.UserID, logEntry.AuditID, logEntry.TriggerReason, logEntry.AffectedSlotsCount, string(detailsJSON)).
		Scan(&logEntry.ID, &logEntry.CreatedAt)
}
