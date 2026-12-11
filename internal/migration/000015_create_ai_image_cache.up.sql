CREATE TABLE IF NOT EXISTS ai_image_cache (
    query_hash VARCHAR(64) PRIMARY KEY,
    canonical_query TEXT NOT NULL,
    keywords TEXT[] NOT NULL DEFAULT '{}',
    images JSONB NOT NULL DEFAULT '[]'::jsonb,
    hit_count INT NOT NULL DEFAULT 1,
    last_used_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ai_image_cache_keywords_gin ON ai_image_cache USING GIN(keywords);
CREATE INDEX IF NOT EXISTS idx_ai_image_cache_last_used ON ai_image_cache (last_used_at DESC);
