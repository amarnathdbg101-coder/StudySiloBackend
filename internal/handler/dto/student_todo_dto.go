package dto

import "goProjectStructure/internal/handler/model"

type CreateStudySubjectRequest struct {
	Name     string `json:"name"`
	ColorHex string `json:"color_hex,omitempty"`
}

type CreateRoutineSlotRequest struct {
	SubjectID   *string `json:"subject_id,omitempty"`
	SubjectName string  `json:"subject_name"`
	Weekday     int     `json:"weekday"` // 1..7
	StartTime   string  `json:"start_time"`
	EndTime     string  `json:"end_time"`
	Notes       string  `json:"notes,omitempty"`
}

type CreateTodoTaskRequest struct {
	SubjectID   *string             `json:"subject_id,omitempty"`
	SubjectName string              `json:"subject_name,omitempty"`
	Title       string              `json:"title"`
	DueDate     *string             `json:"due_date,omitempty"` // YYYY-MM-DD
	TimeSlot    string              `json:"time_slot,omitempty"`
	IsMyDay     bool                `json:"is_my_day"`
	Priority    string              `json:"priority,omitempty"`
	Subtasks    []model.TodoSubtask `json:"subtasks,omitempty"`
}

type UpdateTodoTaskRequest struct {
	Title       *string             `json:"title,omitempty"`
	DueDate     *string             `json:"due_date,omitempty"`
	TimeSlot    *string             `json:"time_slot,omitempty"`
	IsMyDay     *bool               `json:"is_my_day,omitempty"`
	IsCompleted *bool               `json:"is_completed,omitempty"`
	Priority    *string             `json:"priority,omitempty"`
	Subtasks    []model.TodoSubtask `json:"subtasks,omitempty"`
}

type TodoBoardStateResponse struct {
	Subjects []model.StudySubject      `json:"subjects"`
	Routine  []model.WeeklyRoutineSlot `json:"routine"`
	Tasks    []model.StudyTodoTask     `json:"tasks"`
}
