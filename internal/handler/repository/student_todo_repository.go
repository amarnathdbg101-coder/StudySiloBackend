package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"goProjectStructure/internal/handler/model"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// StudentTodoRepository manages PostgreSQL persistence for subjects, weekly routine slots, and To-Do tasks.
type StudentTodoRepository interface {
	ListSubjects(ctx context.Context, userID string) ([]model.StudySubject, error)
	CreateSubject(ctx context.Context, s *model.StudySubject) error
	DeleteSubject(ctx context.Context, id, userID string) error

	ListRoutineSlots(ctx context.Context, userID string) ([]model.WeeklyRoutineSlot, error)
	CreateRoutineSlot(ctx context.Context, slot *model.WeeklyRoutineSlot) error
	DeleteRoutineSlot(ctx context.Context, id, userID string) error

	ListTasks(ctx context.Context, userID string) ([]model.StudyTodoTask, error)
	GetTaskByID(ctx context.Context, id, userID string) (*model.StudyTodoTask, error)
	CreateTask(ctx context.Context, t *model.StudyTodoTask) error
	UpdateTask(ctx context.Context, t *model.StudyTodoTask) error
	DeleteTask(ctx context.Context, id, userID string) error
	HasRoutineTaskForDate(ctx context.Context, userID, routineID string, date time.Time) (bool, error)
	MoveYesterdayBacklogToToday(ctx context.Context, userID string, today time.Time) (int, error)
}

type studentTodoRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewStudentTodoRepo(db *pgxpool.Pool, logger *zap.Logger) StudentTodoRepository {
	return &studentTodoRepo{db: db, logger: logger}
}

func (r *studentTodoRepo) ListSubjects(ctx context.Context, userID string) ([]model.StudySubject, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, name, color_hex, created_at, updated_at
		FROM study_subjects
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.StudySubject
	for rows.Next() {
		var s model.StudySubject
		if err := rows.Scan(&s.ID, &s.UserID, &s.Name, &s.ColorHex, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (r *studentTodoRepo) CreateSubject(ctx context.Context, s *model.StudySubject) error {
	return r.db.QueryRow(ctx, `
		INSERT INTO study_subjects (user_id, name, color_hex, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`, s.UserID, s.Name, s.ColorHex).Scan(&s.ID, &s.CreatedAt, &s.UpdatedAt)
}

func (r *studentTodoRepo) DeleteSubject(ctx context.Context, id, userID string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM study_subjects WHERE id = $1 AND user_id = $2`, id, userID)
	return err
}

func (r *studentTodoRepo) ListRoutineSlots(ctx context.Context, userID string) ([]model.WeeklyRoutineSlot, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, subject_id, subject_name, weekday, start_time, end_time, notes, created_at
		FROM study_weekly_routine
		WHERE user_id = $1
		ORDER BY weekday ASC, start_time ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.WeeklyRoutineSlot
	for rows.Next() {
		var s model.WeeklyRoutineSlot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SubjectID, &s.SubjectName, &s.Weekday, &s.StartTime, &s.EndTime, &s.Notes, &s.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (r *studentTodoRepo) CreateRoutineSlot(ctx context.Context, slot *model.WeeklyRoutineSlot) error {
	return r.db.QueryRow(ctx, `
		INSERT INTO study_weekly_routine (user_id, subject_id, subject_name, weekday, start_time, end_time, notes, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		RETURNING id, created_at
	`, slot.UserID, slot.SubjectID, slot.SubjectName, slot.Weekday, slot.StartTime, slot.EndTime, slot.Notes).
		Scan(&slot.ID, &slot.CreatedAt)
}

func (r *studentTodoRepo) DeleteRoutineSlot(ctx context.Context, id, userID string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM study_weekly_routine WHERE id = $1 AND user_id = $2`, id, userID)
	return err
}

func (r *studentTodoRepo) ListTasks(ctx context.Context, userID string) ([]model.StudyTodoTask, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, subject_id, subject_name, routine_id, title, due_date, time_slot,
		       is_my_day, is_completed, priority, subtasks, completed_at, created_at, updated_at
		FROM study_todo_tasks
		WHERE user_id = $1
		ORDER BY is_completed ASC, time_slot ASC, created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.StudyTodoTask
	for rows.Next() {
		var t model.StudyTodoTask
		var subRaw []byte
		if err := rows.Scan(
			&t.ID, &t.UserID, &t.SubjectID, &t.SubjectName, &t.RoutineID, &t.Title, &t.DueDate, &t.TimeSlot,
			&t.IsMyDay, &t.IsCompleted, &t.Priority, &subRaw, &t.CompletedAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(subRaw, &t.Subtasks)
		if t.Subtasks == nil {
			t.Subtasks = []model.TodoSubtask{}
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (r *studentTodoRepo) GetTaskByID(ctx context.Context, id, userID string) (*model.StudyTodoTask, error) {
	var t model.StudyTodoTask
	var subRaw []byte
	err := r.db.QueryRow(ctx, `
		SELECT id, user_id, subject_id, subject_name, routine_id, title, due_date, time_slot,
		       is_my_day, is_completed, priority, subtasks, completed_at, created_at, updated_at
		FROM study_todo_tasks
		WHERE id = $1 AND user_id = $2
	`, id, userID).Scan(
		&t.ID, &t.UserID, &t.SubjectID, &t.SubjectName, &t.RoutineID, &t.Title, &t.DueDate, &t.TimeSlot,
		&t.IsMyDay, &t.IsCompleted, &t.Priority, &subRaw, &t.CompletedAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(subRaw, &t.Subtasks)
	if t.Subtasks == nil {
		t.Subtasks = []model.TodoSubtask{}
	}
	return &t, nil
}

func (r *studentTodoRepo) CreateTask(ctx context.Context, t *model.StudyTodoTask) error {
	if t.Subtasks == nil {
		t.Subtasks = []model.TodoSubtask{}
	}
	subJSON, _ := json.Marshal(t.Subtasks)
	return r.db.QueryRow(ctx, `
		INSERT INTO study_todo_tasks (
			user_id, subject_id, subject_name, routine_id, title, due_date,
			time_slot, is_my_day, is_completed, priority, subtasks, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`, t.UserID, t.SubjectID, t.SubjectName, t.RoutineID, t.Title, t.DueDate,
		t.TimeSlot, t.IsMyDay, t.IsCompleted, t.Priority, string(subJSON)).
		Scan(&t.ID, &t.CreatedAt, &t.UpdatedAt)
}

func (r *studentTodoRepo) UpdateTask(ctx context.Context, t *model.StudyTodoTask) error {
	if t.Subtasks == nil {
		t.Subtasks = []model.TodoSubtask{}
	}
	subJSON, _ := json.Marshal(t.Subtasks)
	_, err := r.db.Exec(ctx, `
		UPDATE study_todo_tasks
		SET title = $1, due_date = $2, time_slot = $3, is_my_day = $4,
		    is_completed = $5, priority = $6, subtasks = $7::jsonb,
		    completed_at = $8, routine_id = $9, updated_at = NOW()
		WHERE id = $10 AND user_id = $11
	`, t.Title, t.DueDate, t.TimeSlot, t.IsMyDay, t.IsCompleted, t.Priority, string(subJSON), t.CompletedAt, t.RoutineID, t.ID, t.UserID)
	return err
}

func (r *studentTodoRepo) DeleteTask(ctx context.Context, id, userID string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM study_todo_tasks WHERE id = $1 AND user_id = $2`, id, userID)
	return err
}

func (r *studentTodoRepo) HasRoutineTaskForDate(ctx context.Context, userID, routineID string, date time.Time) (bool, error) {
	var exists bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM study_todo_tasks
			WHERE user_id = $1 AND routine_id = $2 AND due_date = $3::date
		)
	`, userID, routineID, date.Format("2006-01-02")).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("failed checking routine task: %w", err)
	}
	return exists, nil
}

func (r *studentTodoRepo) MoveYesterdayBacklogToToday(ctx context.Context, userID string, today time.Time) (int, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE study_todo_tasks
		SET due_date = $2::date, is_my_day = TRUE, updated_at = NOW()
		WHERE user_id = $1 AND is_completed = FALSE AND due_date IS NOT NULL AND due_date < $2::date
	`, userID, today.Format("2006-01-02"))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
