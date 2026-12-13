package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/handler/repository"
)

// StudentTodoService manages manual To-Do tasks, Subjects/Syllabus checklists, and Weekly Routine auto-rotation.
type StudentTodoService interface {
	GetBoardState(ctx context.Context, userID string) (*dto.TodoBoardStateResponse, error)
	CreateSubject(ctx context.Context, userID string, req dto.CreateStudySubjectRequest) (*model.StudySubject, error)
	DeleteSubject(ctx context.Context, id, userID string) error

	CreateRoutineSlot(ctx context.Context, userID string, req dto.CreateRoutineSlotRequest) (*model.WeeklyRoutineSlot, error)
	DeleteRoutineSlot(ctx context.Context, id, userID string) error

	CreateTask(ctx context.Context, userID string, req dto.CreateTodoTaskRequest) (*model.StudyTodoTask, error)
	UpdateTask(ctx context.Context, id, userID string, req dto.UpdateTodoTaskRequest) (*model.StudyTodoTask, error)
	DeleteTask(ctx context.Context, id, userID string) error
	MoveBacklogToToday(ctx context.Context, userID string) (int, error)
}

type studentTodoService struct {
	repo repository.StudentTodoRepository
}

func NewStudentTodoService(repo repository.StudentTodoRepository) StudentTodoService {
	return &studentTodoService{repo: repo}
}

func isoWeekday(t time.Time) int {
	w := int(t.Weekday())
	if w == 0 {
		return 7
	}
	return w
}

func (s *studentTodoService) GetBoardState(ctx context.Context, userID string) (*dto.TodoBoardStateResponse, error) {
	subjects, err := s.repo.ListSubjects(ctx, userID)
	if err != nil {
		return nil, err
	}
	routine, err := s.repo.ListRoutineSlots(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Auto-rotate today's Weekly Routine slots into My Day (once per date per slot)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayWeekday := isoWeekday(today)

	existingTasks, err := s.repo.ListTasks(ctx, userID)
	if err != nil {
		return nil, err
	}

	for _, slot := range routine {
		if slot.Weekday != todayWeekday {
			continue
		}
		exists, err := s.repo.HasRoutineTaskForDate(ctx, userID, slot.ID, today)
		if err != nil || exists {
			continue
		}

		routineID := slot.ID

		// Scan oldest-first so Chapter 1 is promoted before Chapter 2/3
		var promoted bool
		if strings.TrimSpace(slot.Notes) == "" {
			for i := len(existingTasks) - 1; i >= 0; i-- {
				t := &existingTasks[i]
				if !t.IsCompleted && !t.IsMyDay && strings.EqualFold(t.SubjectName, slot.SubjectName) {
					t.IsMyDay = true
					t.DueDate = &today
					if t.TimeSlot == "" {
						t.TimeSlot = slot.StartTime
					}
					t.RoutineID = &routineID
					if err := s.repo.UpdateTask(ctx, t); err == nil {
						promoted = true
					}
					break
				}
			}
		}
		if promoted {
			continue
		}

		title := slot.SubjectName
		if strings.TrimSpace(slot.Notes) != "" {
			title = fmt.Sprintf("%s — %s", slot.SubjectName, strings.TrimSpace(slot.Notes))
		}

		newTask := &model.StudyTodoTask{
			UserID:      userID,
			SubjectID:   slot.SubjectID,
			SubjectName: slot.SubjectName,
			RoutineID:   &routineID,
			Title:       title,
			DueDate:     &today,
			TimeSlot:    slot.StartTime,
			IsMyDay:     true,
			Priority:    "medium",
			Subtasks:    []model.TodoSubtask{},
		}
		_ = s.repo.CreateTask(ctx, newTask)
	}

	tasks, err := s.repo.ListTasks(ctx, userID)
	if err != nil {
		return nil, err
	}

	if subjects == nil {
		subjects = []model.StudySubject{}
	}
	if routine == nil {
		routine = []model.WeeklyRoutineSlot{}
	}
	if tasks == nil {
		tasks = []model.StudyTodoTask{}
	}

	return &dto.TodoBoardStateResponse{
		Subjects: subjects,
		Routine:  routine,
		Tasks:    tasks,
	}, nil
}

func (s *studentTodoService) CreateSubject(ctx context.Context, userID string, req dto.CreateStudySubjectRequest) (*model.StudySubject, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("subject name is required")
	}
	color := strings.TrimSpace(req.ColorHex)
	if color == "" {
		color = "#2563EB"
	}
	subj := &model.StudySubject{
		UserID:   userID,
		Name:     name,
		ColorHex: color,
	}
	if err := s.repo.CreateSubject(ctx, subj); err != nil {
		return nil, err
	}
	return subj, nil
}

func (s *studentTodoService) DeleteSubject(ctx context.Context, id, userID string) error {
	return s.repo.DeleteSubject(ctx, id, userID)
}

func (s *studentTodoService) CreateRoutineSlot(ctx context.Context, userID string, req dto.CreateRoutineSlotRequest) (*model.WeeklyRoutineSlot, error) {
	name := strings.TrimSpace(req.SubjectName)
	if name == "" {
		return nil, fmt.Errorf("subject name is required")
	}
	if req.Weekday < 1 || req.Weekday > 7 {
		return nil, fmt.Errorf("weekday must be between 1 (Mon) and 7 (Sun)")
	}
	start := strings.TrimSpace(req.StartTime)
	if start == "" {
		start = "06:00"
	}
	end := strings.TrimSpace(req.EndTime)
	if end == "" {
		end = "07:00"
	}
	slot := &model.WeeklyRoutineSlot{
		UserID:      userID,
		SubjectID:   req.SubjectID,
		SubjectName: name,
		Weekday:     req.Weekday,
		StartTime:   start,
		EndTime:     end,
		Notes:       strings.TrimSpace(req.Notes),
	}
	if err := s.repo.CreateRoutineSlot(ctx, slot); err != nil {
		return nil, err
	}
	return slot, nil
}

func (s *studentTodoService) DeleteRoutineSlot(ctx context.Context, id, userID string) error {
	return s.repo.DeleteRoutineSlot(ctx, id, userID)
}

func (s *studentTodoService) CreateTask(ctx context.Context, userID string, req dto.CreateTodoTaskRequest) (*model.StudyTodoTask, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, fmt.Errorf("task title is required")
	}
	prio := strings.ToLower(strings.TrimSpace(req.Priority))
	if prio != "high" && prio != "medium" && prio != "low" {
		prio = "medium"
	}

	var due *time.Time
	if req.DueDate != nil && strings.TrimSpace(*req.DueDate) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(*req.DueDate)); err == nil {
			due = &parsed
		}
	} else if req.IsMyDay {
		now := time.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		due = &today
	}

	task := &model.StudyTodoTask{
		UserID:      userID,
		SubjectID:   req.SubjectID,
		SubjectName: strings.TrimSpace(req.SubjectName),
		Title:       title,
		DueDate:     due,
		TimeSlot:    strings.TrimSpace(req.TimeSlot),
		IsMyDay:     req.IsMyDay,
		Priority:    prio,
		Subtasks:    req.Subtasks,
	}
	if err := s.repo.CreateTask(ctx, task); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *studentTodoService) UpdateTask(ctx context.Context, id, userID string, req dto.UpdateTodoTaskRequest) (*model.StudyTodoTask, error) {
	task, err := s.repo.GetTaskByID(ctx, id, userID)
	if err != nil {
		return nil, fmt.Errorf("task not found")
	}
	if req.Title != nil {
		task.Title = strings.TrimSpace(*req.Title)
	}
	if req.TimeSlot != nil {
		task.TimeSlot = strings.TrimSpace(*req.TimeSlot)
	}
	if req.IsMyDay != nil {
		task.IsMyDay = *req.IsMyDay
		if *req.IsMyDay && task.DueDate == nil {
			now := time.Now()
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			task.DueDate = &today
		}
	}
	if req.IsCompleted != nil {
		task.IsCompleted = *req.IsCompleted
		if task.IsCompleted {
			now := time.Now()
			task.CompletedAt = &now
		} else {
			task.CompletedAt = nil
		}
	}
	if req.Priority != nil {
		task.Priority = strings.ToLower(strings.TrimSpace(*req.Priority))
	}
	if req.DueDate != nil {
		if strings.TrimSpace(*req.DueDate) == "" {
			task.DueDate = nil
		} else if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(*req.DueDate)); err == nil {
			task.DueDate = &parsed
		}
	}
	if req.Subtasks != nil {
		task.Subtasks = req.Subtasks
	}

	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *studentTodoService) DeleteTask(ctx context.Context, id, userID string) error {
	return s.repo.DeleteTask(ctx, id, userID)
}

func (s *studentTodoService) MoveBacklogToToday(ctx context.Context, userID string) (int, error) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return s.repo.MoveYesterdayBacklogToToday(ctx, userID, today)
}
