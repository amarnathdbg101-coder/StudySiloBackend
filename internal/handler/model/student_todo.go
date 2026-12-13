package model

import "time"

// StudySubject represents a student-created subject/syllabus folder.
type StudySubject struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Name      string    `json:"name"`
	ColorHex  string    `json:"color_hex"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// WeeklyRoutineSlot represents a recurring classroom-style weekly timetable slot (Mon=1 .. Sun=7).
type WeeklyRoutineSlot struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	SubjectID   *string   `json:"subject_id,omitempty"`
	SubjectName string    `json:"subject_name"`
	Weekday     int       `json:"weekday"` // 1=Monday .. 7=Sunday
	StartTime   string    `json:"start_time"`
	EndTime     string    `json:"end_time"`
	Notes       string    `json:"notes"`
	CreatedAt   time.Time `json:"created_at"`
}

// TodoSubtask represents an individual step inside a To-Do task.
type TodoSubtask struct {
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// StudyTodoTask represents a flexible To-Do task (My Day, Syllabus item, or auto-rotated Routine item).
type StudyTodoTask struct {
	ID          string        `json:"id"`
	UserID      string        `json:"user_id"`
	SubjectID   *string       `json:"subject_id,omitempty"`
	SubjectName string        `json:"subject_name"`
	RoutineID   *string       `json:"routine_id,omitempty"`
	Title       string        `json:"title"`
	DueDate     *time.Time    `json:"due_date,omitempty"`
	TimeSlot    string        `json:"time_slot"` // HH:MM (optional)
	IsMyDay     bool          `json:"is_my_day"`
	IsCompleted bool          `json:"is_completed"`
	Priority    string        `json:"priority"` // high, medium, low
	Subtasks    []TodoSubtask `json:"subtasks"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}
