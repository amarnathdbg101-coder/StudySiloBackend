-- Migration 000016: Analytics-ready Study Planner Engine Tables
-- Har ek PDF syllabus audit, topic status, Q&A preferences, timetable slot, focus session aur rebalance log permanently store hota hai.

CREATE TABLE IF NOT EXISTS syllabus_audits (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    exam_name VARCHAR(250) NOT NULL DEFAULT '',
    exam_date DATE,
    source_filename VARCHAR(300) NOT NULL DEFAULT '',
    file_size_bytes BIGINT NOT NULL DEFAULT 0,
    raw_extracted_text TEXT NOT NULL DEFAULT '',
    ai_audit_summary TEXT NOT NULL DEFAULT '',
    total_estimated_hours NUMERIC(8,2) NOT NULL DEFAULT 0,
    status VARCHAR(32) NOT NULL DEFAULT 'processing', -- processing, ready, failed
    progress_pct INT NOT NULL DEFAULT 0,
    progress_message TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_syllabus_audits_user_created ON syllabus_audits(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS syllabus_topics (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    audit_id UUID NOT NULL REFERENCES syllabus_audits(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sort_order INT NOT NULL DEFAULT 0,
    unit_name VARCHAR(250) NOT NULL DEFAULT '',
    topic_name VARCHAR(300) NOT NULL,
    weightage VARCHAR(16) NOT NULL DEFAULT 'medium', -- high, medium, low
    estimated_marks_pct NUMERIC(5,2) NOT NULL DEFAULT 0,
    estimated_hours NUMERIC(6,2) NOT NULL DEFAULT 2.0,
    prerequisite_topic VARCHAR(300) NOT NULL DEFAULT '',
    user_status VARCHAR(24) NOT NULL DEFAULT 'remaining', -- remaining, in_progress, weak, strong, done
    mastery_pct INT NOT NULL DEFAULT 0,
    actual_minutes_spent INT NOT NULL DEFAULT 0,
    last_studied_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_syllabus_topics_audit ON syllabus_topics(audit_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_syllabus_topics_user_status ON syllabus_topics(user_id, user_status, weightage);

CREATE TABLE IF NOT EXISTS planner_preferences (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    audit_id UUID REFERENCES syllabus_audits(id) ON DELETE SET NULL,
    weekday_hours NUMERIC(4,2) NOT NULL DEFAULT 3.5,
    weekend_hours NUMERIC(4,2) NOT NULL DEFAULT 6.0,
    preferred_windows JSONB NOT NULL DEFAULT '[]',
    blocked_windows JSONB NOT NULL DEFAULT '[]',
    session_minutes INT NOT NULL DEFAULT 50,
    priority_strategy VARCHAR(64) NOT NULL DEFAULT 'weak_high_weightage_first',
    mock_day VARCHAR(24) NOT NULL DEFAULT 'Sunday',
    custom_notes TEXT NOT NULL DEFAULT '',
    raw_qa_json JSONB NOT NULL DEFAULT '[]',
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_planner_preferences_user_active ON planner_preferences(user_id, is_active, created_at DESC);

CREATE TABLE IF NOT EXISTS study_timetable_slots (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    roadmap_id UUID REFERENCES ai_roadmaps(id) ON DELETE SET NULL,
    audit_id UUID REFERENCES syllabus_audits(id) ON DELETE CASCADE,
    topic_id UUID REFERENCES syllabus_topics(id) ON DELETE SET NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slot_date DATE NOT NULL,
    start_time VARCHAR(16) NOT NULL, -- HH:MM (24h)
    end_time VARCHAR(16) NOT NULL,   -- HH:MM (24h)
    planned_minutes INT NOT NULL DEFAULT 50,
    actual_minutes INT NOT NULL DEFAULT 0,
    topic_name VARCHAR(300) NOT NULL,
    unit_name VARCHAR(250) NOT NULL DEFAULT '',
    focus_area VARCHAR(64) NOT NULL DEFAULT 'Theory & Concept',
    priority VARCHAR(16) NOT NULL DEFAULT 'medium',
    weightage VARCHAR(16) NOT NULL DEFAULT 'medium',
    status VARCHAR(24) NOT NULL DEFAULT 'pending', -- pending, in_progress, completed, missed, skipped, rescheduled
    quiz_score_pct NUMERIC(5,2),
    completed_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_timetable_slots_user_date ON study_timetable_slots(user_id, slot_date, start_time);
CREATE INDEX IF NOT EXISTS idx_timetable_slots_topic_status ON study_timetable_slots(user_id, topic_id, status);

CREATE TABLE IF NOT EXISTS study_session_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slot_id UUID REFERENCES study_timetable_slots(id) ON DELETE SET NULL,
    topic_id UUID REFERENCES syllabus_topics(id) ON DELETE SET NULL,
    started_at TIMESTAMP WITH TIME ZONE NOT NULL,
    ended_at TIMESTAMP WITH TIME ZONE NOT NULL,
    duration_minutes INT NOT NULL DEFAULT 0,
    completion_type VARCHAR(32) NOT NULL DEFAULT 'completed', -- completed, stopped_early, interrupted
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_study_session_logs_user_created ON study_session_logs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS timetable_rebalance_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    audit_id UUID REFERENCES syllabus_audits(id) ON DELETE SET NULL,
    trigger_reason VARCHAR(64) NOT NULL, -- missed_slots, low_quiz_score, manual_rebalance
    affected_slots_count INT NOT NULL DEFAULT 0,
    details_json JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_rebalance_logs_user ON timetable_rebalance_logs(user_id, created_at DESC);
