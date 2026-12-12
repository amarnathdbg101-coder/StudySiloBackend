package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/handler/repository"
	"goProjectStructure/internal/middleware"
	"goProjectStructure/internal/reuse/ai"
)

type StudyPlanService interface {
	CreateStudyPlan(ctx context.Context, userID string, req dto.CreateStudyPlanRequest) (*model.StudyPlan, error)
	ListStudyPlans(ctx context.Context, userID string) ([]*model.StudyPlan, error)
	UpdateStudyPlan(ctx context.Context, id, userID string, req dto.UpdateStudyPlanRequest) (*model.StudyPlan, error)
	DeleteStudyPlan(ctx context.Context, id, userID string) error
	RecordStudyTime(ctx context.Context, userID string, req dto.RecordStudyTimeRequest) (*model.CognitiveProfile, error)

	// AI Roadmap CRUD - AI se generate aur DB mein save/manage karne ke liye
	GenerateAIStudyPlan(ctx context.Context, userID string, req dto.GenerateAIStudyPlanRequest) (*dto.GenerateAIStudyPlanResponse, error)
	SaveRoadmap(ctx context.Context, userID string, req dto.SaveRoadmapRequest) (*model.AIRoadmap, error)
	GetRoadmap(ctx context.Context, id, userID string) (*model.AIRoadmap, error)
	ListRoadmaps(ctx context.Context, userID string) ([]*model.AIRoadmap, error)
	UpdateRoadmap(ctx context.Context, id, userID string, req dto.UpdateRoadmapRequest) (*model.AIRoadmap, error)
	DeleteRoadmap(ctx context.Context, id, userID string) error
}

type studyPlanService struct {
	repo         repository.StudyPlanRepository
	roadmapRepo  repository.AIRoadmapRepository // AI roadmaps ke liye alag repo
	orchestrator *ai.Orchestrator
}

func NewStudyPlanService(repo repository.StudyPlanRepository, roadmapRepo repository.AIRoadmapRepository, orchestrator *ai.Orchestrator) StudyPlanService {
	return &studyPlanService{
		repo:         repo,
		roadmapRepo:  roadmapRepo,
		orchestrator: orchestrator,
	}
}

func (s *studyPlanService) CreateStudyPlan(ctx context.Context, userID string, req dto.CreateStudyPlanRequest) (*model.StudyPlan, error) {
	priority := strings.ToLower(req.Priority)
	if priority == "" {
		priority = "medium"
	}

	var dueDate *time.Time
	if req.DueDate != nil && *req.DueDate != "" {
		if t, err := time.Parse(time.RFC3339, *req.DueDate); err == nil {
			dueDate = &t
		}
	}

	plan := &model.StudyPlan{
		UserID:      userID,
		CourseID:    req.CourseID,
		Title:       req.Title,
		DueDate:     dueDate,
		IsCompleted: false,
		Priority:    priority,
	}

	if err := s.repo.Create(ctx, plan); err != nil {
		return nil, fmt.Errorf("failed to create study plan: %w", err)
	}
	return plan, nil
}

func (s *studyPlanService) ListStudyPlans(ctx context.Context, userID string) ([]*model.StudyPlan, error) {
	return s.repo.ListByUser(ctx, userID)
}

func (s *studyPlanService) UpdateStudyPlan(ctx context.Context, id, userID string, req dto.UpdateStudyPlanRequest) (*model.StudyPlan, error) {
	plan, err := s.repo.GetByID(ctx, id, userID)
	if err != nil || plan == nil {
		return nil, fmt.Errorf("study plan not found")
	}

	if req.Title != nil {
		plan.Title = *req.Title
	}
	if req.IsCompleted != nil {
		plan.IsCompleted = *req.IsCompleted
	}
	if req.Priority != nil {
		plan.Priority = strings.ToLower(*req.Priority)
	}

	if err := s.repo.Update(ctx, plan); err != nil {
		return nil, fmt.Errorf("failed to update study plan: %w", err)
	}
	return plan, nil
}

func (s *studyPlanService) DeleteStudyPlan(ctx context.Context, id, userID string) error {
	return s.repo.Delete(ctx, id, userID)
}

func (s *studyPlanService) RecordStudyTime(ctx context.Context, userID string, req dto.RecordStudyTimeRequest) (*model.CognitiveProfile, error) {
	return s.repo.RecordStudyMinutes(ctx, userID, req.Minutes)
}

// GenerateAIStudyPlan - AI se spaced repetition roadmap generate karo
// Agar req.SaveToDB == true hai toh result automatically DB mein save ho jaata hai
func (s *studyPlanService) GenerateAIStudyPlan(ctx context.Context, userID string, req dto.GenerateAIStudyPlanRequest) (*dto.GenerateAIStudyPlanResponse, error) {
	if s.orchestrator == nil {
		return nil, fmt.Errorf("AI orchestrator not initialized")
	}

	subjectsPerDay := req.SubjectsPerDay
	if subjectsPerDay <= 0 {
		subjectsPerDay = len(req.Syllabus)
		if subjectsPerDay > 3 {
			subjectsPerDay = 3
		}
	}
	if subjectsPerDay > len(req.Syllabus) {
		subjectsPerDay = len(req.Syllabus)
	}
	if subjectsPerDay < 1 {
		subjectsPerDay = 1
	}

	dailyHours := req.DailyHours
	if dailyHours <= 0 {
		dailyHours = 4.0
	}
	minsPerTask := int((dailyHours * 60.0) / float64(subjectsPerDay))
	if minsPerTask < 20 {
		minsPerTask = 20
	}

	systemPrompt := fmt.Sprintf(`You are an expert academic curriculum designer and active recall study planner.
CRITICAL TIMETABLE RULE:
- The student provided %d syllabus subjects/modules and wants to study %d DIFFERENT subjects per day (%.1f hours/day total, ~%d minutes per subject task).
- For EACH day (from day_number 1 up to target_days, at least 7 days or target_days if smaller), generate EXACTLY %d tasks — ONE topic per DIFFERENT subject in round-robin rotation so ALL %d subjects are covered fairly across the week!
- NEVER put multiple topics from the same subject on the same day.
- Each task MUST set "subject" to the exact syllabus subject name it belongs to, "title" to the specific 1-day topic from that subject, and "duration_minutes" to %d.

Generate a structured study roadmap strictly in JSON format matching this schema:
{
  "exam_name": "string",
  "overview": "string (high-level strategy & multi-subject rotation advice)",
  "schedule": [
    {
      "day_number": 1,
      "subject": "Exact Subject Name from Syllabus",
      "title": "Specific 1-Day Topic Title",
      "focus_area": "Core Concept / Derivation / Problem Solving / PYQ Recall",
      "priority": "high | medium | low",
      "duration_minutes": %d,
      "subtasks": ["Action task 1", "Action task 2"]
    }
  ]
}`, len(req.Syllabus), subjectsPerDay, dailyHours, minsPerTask, subjectsPerDay, len(req.Syllabus), minsPerTask, minsPerTask)
	aiLanguage := middleware.GetAILanguage(ctx)
	systemPrompt += ai.BuildLanguageInstruction(aiLanguage)

	planDays := req.TargetDays
	if planDays > 14 {
		planDays = 14
	}
	userPrompt := fmt.Sprintf("Exam Name: %s\nTarget Study Days: %d (generate schedule for Days 1..%d)\nSubjects Per Day: %d\nDaily Hours: %.1f\nSyllabus Subjects:\n- %s",
		req.ExamName, req.TargetDays, planDays, subjectsPerDay, dailyHours, strings.Join(req.Syllabus, "\n- "))

	var response dto.GenerateAIStudyPlanResponse
	if err := s.orchestrator.GenerateStructured(ctx, systemPrompt, userPrompt, &response); err != nil || len(response.Schedule) == 0 {
		// Round-robin multi-subject fallback generator across all provided syllabus subjects
		var fallbackTasks []dto.GeneratedStudyTask
		focusModes := []string{"Core Concept & Theory", "Problem Solving & Numericals", "PYQ Active Recall", "Spaced Review"}
		cursor := 0
		for d := 1; d <= planDays; d++ {
			for slot := 0; slot < subjectsPerDay; slot++ {
				subj := req.Syllabus[cursor%len(req.Syllabus)]
				phaseNum := (cursor / len(req.Syllabus)) + 1
				focus := focusModes[(d+slot-1)%len(focusModes)]
				fallbackTasks = append(fallbackTasks, dto.GeneratedStudyTask{
					DayNumber:       d,
					Subject:         subj,
					Title:           fmt.Sprintf("%s — Unit %d: %s", subj, phaseNum, focus),
					FocusArea:       focus,
					Priority:        "high",
					DurationMinutes: minsPerTask,
					Subtasks: []string{
						fmt.Sprintf("Cover 1 focused topic from %s (%d min)", subj, minsPerTask),
						"Solve 5-10 practice questions & note key formulas",
					},
				})
				cursor++
			}
		}
		response = dto.GenerateAIStudyPlanResponse{
			ExamName: req.ExamName,
			Overview: fmt.Sprintf("Balanced %d-subject/day rotation plan covering all %d syllabus subjects (%.1f hrs/day).", subjectsPerDay, len(req.Syllabus), dailyHours),
			Schedule: fallbackTasks,
		}
	} else {
		// Ensure every AI-generated task has subject & duration_minutes populated cleanly
		for i := range response.Schedule {
			if strings.TrimSpace(response.Schedule[i].ID) == "" {
				response.Schedule[i].ID = fmt.Sprintf("task-d%d-%d", response.Schedule[i].DayNumber, i)
			}
			if strings.TrimSpace(response.Schedule[i].Subject) == "" && len(req.Syllabus) > 0 {
				response.Schedule[i].Subject = req.Syllabus[i%len(req.Syllabus)]
			}
			if response.Schedule[i].DurationMinutes <= 0 {
				response.Schedule[i].DurationMinutes = minsPerTask
			}
		}
	}

	// Agar save_to_db flag true hai toh automatically DB mein persist karo
	if req.SaveToDB && userID != "guest-user" && userID != "" {
		savedRoadmap, saveErr := s.SaveRoadmap(ctx, userID, dto.SaveRoadmapRequest{
			ExamName:   response.ExamName,
			Overview:   response.Overview,
			Syllabus:   req.Syllabus,
			TargetDays: req.TargetDays,
			Schedule:   response.Schedule,
		})
		if saveErr == nil {
			response.RoadmapID = &savedRoadmap.ID
		}
	}

	return &response, nil
}

// SaveRoadmap - already generated roadmap ko explicitly DB mein save karo (Create)
func (s *studyPlanService) SaveRoadmap(ctx context.Context, userID string, req dto.SaveRoadmapRequest) (*model.AIRoadmap, error) {
	// DTO ke GeneratedStudyTask ko model.RoadmapTask mein convert karo
	tasks := make([]model.RoadmapTask, len(req.Schedule))
	for i, t := range req.Schedule {
		taskID := strings.TrimSpace(t.ID)
		if taskID == "" {
			taskID = fmt.Sprintf("task-d%d-%d", t.DayNumber, i)
		}
		tasks[i] = model.RoadmapTask{
			ID:              taskID,
			DayNumber:       t.DayNumber,
			Subject:         t.Subject,
			Title:           t.Title,
			FocusArea:       t.FocusArea,
			Priority:        t.Priority,
			DurationMinutes: t.DurationMinutes,
			IsCompleted:     t.IsCompleted,
			Subtasks:        t.Subtasks,
		}
	}

	roadmap := &model.AIRoadmap{
		UserID:         userID,
		ExamName:       req.ExamName,
		Overview:       req.Overview,
		SyllabusTopics: req.Syllabus,
		TargetDays:     req.TargetDays,
		Schedule:       tasks,
		IsActive:       true,
	}

	if err := s.roadmapRepo.Create(ctx, roadmap); err != nil {
		return nil, fmt.Errorf("failed to save roadmap: %w", err)
	}
	return roadmap, nil
}

// GetRoadmap - ek roadmap fetch karo by ID
func (s *studyPlanService) GetRoadmap(ctx context.Context, id, userID string) (*model.AIRoadmap, error) {
	roadmap, err := s.roadmapRepo.GetByID(ctx, id, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get roadmap: %w", err)
	}
	if roadmap == nil {
		return nil, fmt.Errorf("roadmap not found")
	}
	return roadmap, nil
}

// ListRoadmaps - user ke saare saved roadmaps list karo
func (s *studyPlanService) ListRoadmaps(ctx context.Context, userID string) ([]*model.AIRoadmap, error) {
	roadmaps, err := s.roadmapRepo.ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list roadmaps: %w", err)
	}
	if roadmaps == nil {
		return []*model.AIRoadmap{}, nil
	}
	return roadmaps, nil
}

// UpdateRoadmap - existing roadmap ka content update karo (PATCH)
func (s *studyPlanService) UpdateRoadmap(ctx context.Context, id, userID string, req dto.UpdateRoadmapRequest) (*model.AIRoadmap, error) {
	// Pehle existing roadmap fetch karo
	roadmap, err := s.roadmapRepo.GetByID(ctx, id, userID)
	if err != nil || roadmap == nil {
		return nil, fmt.Errorf("roadmap not found or unauthorized")
	}

	// Sirf woh fields update karo jo request mein aaye hain
	if req.ExamName != nil {
		roadmap.ExamName = *req.ExamName
	}
	if req.Overview != nil {
		roadmap.Overview = *req.Overview
	}
	if req.IsActive != nil {
		roadmap.IsActive = *req.IsActive
	}
	if len(req.Schedule) > 0 {
		tasks := make([]model.RoadmapTask, len(req.Schedule))
		for i, t := range req.Schedule {
			taskID := strings.TrimSpace(t.ID)
			if taskID == "" {
				taskID = fmt.Sprintf("task-d%d-%d", t.DayNumber, i)
			}
			tasks[i] = model.RoadmapTask{
				ID:              taskID,
				DayNumber:       t.DayNumber,
				Subject:         t.Subject,
				Title:           t.Title,
				FocusArea:       t.FocusArea,
				Priority:        t.Priority,
				DurationMinutes: t.DurationMinutes,
				IsCompleted:     t.IsCompleted,
				Subtasks:        t.Subtasks,
			}
		}
		roadmap.Schedule = tasks
	}

	if err := s.roadmapRepo.Update(ctx, roadmap); err != nil {
		return nil, fmt.Errorf("failed to update roadmap: %w", err)
	}
	return roadmap, nil
}

// DeleteRoadmap - roadmap permanently delete karo
func (s *studyPlanService) DeleteRoadmap(ctx context.Context, id, userID string) error {
	if err := s.roadmapRepo.Delete(ctx, id, userID); err != nil {
		return fmt.Errorf("failed to delete roadmap: %w", err)
	}
	return nil
}

