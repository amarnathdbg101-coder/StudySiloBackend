-- Migration 000016: Simple Student To-Do, Subjects Syllabus & Weekly Routine Tables

CREATE TABLE IF NOT EXISTS study_subjects (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(150) NOT NULL,
    color_hex VARCHAR(16) NOT NULL DEFAULT '#2563EB',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_study_subjects_user ON study_subjects(user_id, created_at ASC);

CREATE TABLE IF NOT EXISTS study_weekly_routine (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject_id UUID REFERENCES study_subjects(id) ON DELETE SET NULL,
    subject_name VARCHAR(150) NOT NULL,
    weekday INT NOT NULL, -- 1=Mon ... 7=Sun
    start_time VARCHAR(16) NOT NULL DEFAULT '06:00',
    end_time VARCHAR(16) NOT NULL DEFAULT '07:00',
    notes VARCHAR(300) NOT NULL DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_study_weekly_routine_user_day ON study_weekly_routine(user_id, weekday, start_time);

CREATE TABLE IF NOT EXISTS study_todo_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject_id UUID REFERENCES study_subjects(id) ON DELETE SET NULL,
    subject_name VARCHAR(150) NOT NULL DEFAULT '',
    routine_id UUID REFERENCES study_weekly_routine(id) ON DELETE SET NULL,
    title VARCHAR(300) NOT NULL,
    due_date DATE,
    time_slot VARCHAR(16) NOT NULL DEFAULT '', -- HH:MM (optional)
    is_my_day BOOLEAN NOT NULL DEFAULT FALSE,
    is_completed BOOLEAN NOT NULL DEFAULT FALSE,
    priority VARCHAR(16) NOT NULL DEFAULT 'medium', -- high, medium, low
    subtasks JSONB NOT NULL DEFAULT '[]', -- [{"title": "...", "done": false}]
    completed_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_study_todo_tasks_user_day ON study_todo_tasks(user_id, is_my_day, due_date, is_completed);
CREATE INDEX IF NOT EXISTS idx_study_todo_tasks_subject ON study_todo_tasks(user_id, subject_id);
