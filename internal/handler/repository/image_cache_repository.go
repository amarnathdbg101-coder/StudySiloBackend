package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/reuse/ai"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

const imageCacheMinJaccard = 0.75

// ImageCacheRepository permanently caches verified Serper image results in PostgreSQL
// so repeated or equivalent study queries consume zero Serper API tokens.
type ImageCacheRepository interface {
	Get(ctx context.Context, queryHash string, keywords []string) ([]model.ReferenceImage, error)
	Set(ctx context.Context, queryHash, canonicalQuery string, keywords []string, images []model.ReferenceImage) error
}

type imageCacheRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewImageCacheRepo(db *pgxpool.Pool, logger *zap.Logger) ImageCacheRepository {
	return &imageCacheRepo{db: db, logger: logger}
}

func (r *imageCacheRepo) Get(ctx context.Context, queryHash string, keywords []string) ([]model.ReferenceImage, error) {
	if r == nil || r.db == nil || queryHash == "" {
		return nil, nil
	}

	// 1. Exact primary-key lookup (100% exact canonical match)
	var rawImages []byte
	err := r.db.QueryRow(ctx, `
		SELECT images
		FROM ai_image_cache
		WHERE query_hash = $1
		LIMIT 1
	`, queryHash).Scan(&rawImages)

	if err == nil && len(rawImages) > 2 {
		var imgs []model.ReferenceImage
		if uErr := json.Unmarshal(rawImages, &imgs); uErr == nil && len(imgs) > 0 {
			r.bumpHitCountAsync(queryHash)
			return imgs, nil
		}
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Strict GIN-indexed keyword overlap lookup with Jaccard >= 0.75 guard
	// Prevents false reuse like "dbms" matching "dbms normalization 1nf 2nf"
	if len(keywords) == 0 {
		return nil, nil
	}

	rows, qErr := r.db.Query(ctx, `
		SELECT query_hash, keywords, images
		FROM ai_image_cache
		WHERE keywords && $1::text[]
		ORDER BY hit_count DESC
		LIMIT 15
	`, keywords)
	if qErr != nil {
		return nil, qErr
	}
	defer rows.Close()

	var (
		bestHash   string
		bestSim    float64
		bestImages []model.ReferenceImage
	)

	for rows.Next() {
		var (
			rowHash    string
			rowKW      []string
			rowImgJSON []byte
		)
		if scanErr := rows.Scan(&rowHash, &rowKW, &rowImgJSON); scanErr != nil {
			continue
		}
		sim := ai.JaccardSimilarity(keywords, rowKW)
		if sim >= imageCacheMinJaccard && sim > bestSim && len(rowImgJSON) > 2 {
			var imgs []model.ReferenceImage
			if uErr := json.Unmarshal(rowImgJSON, &imgs); uErr == nil && len(imgs) > 0 {
				bestSim = sim
				bestHash = rowHash
				bestImages = imgs
			}
		}
	}

	if len(bestImages) > 0 {
		r.bumpHitCountAsync(bestHash)
		return bestImages, nil
	}

	return nil, rows.Err()
}

func (r *imageCacheRepo) Set(ctx context.Context, queryHash, canonicalQuery string, keywords []string, images []model.ReferenceImage) error {
	if r == nil || r.db == nil || queryHash == "" || len(images) == 0 {
		return nil
	}

	imgBytes, err := json.Marshal(images)
	if err != nil {
		return err
	}
	if keywords == nil {
		keywords = []string{}
	}

	_, err = r.db.Exec(ctx, `
		INSERT INTO ai_image_cache (query_hash, canonical_query, keywords, images, hit_count, last_used_at, created_at)
		VALUES ($1, $2, $3, $4::jsonb, 1, NOW(), NOW())
		ON CONFLICT (query_hash) DO UPDATE SET
			images = EXCLUDED.images,
			last_used_at = NOW()
	`, queryHash, canonicalQuery, keywords, string(imgBytes))

	if err != nil && r.logger != nil {
		r.logger.Warn("Failed to persist AI image cache in PostgreSQL", zap.Error(err))
	}
	return err
}

func (r *imageCacheRepo) bumpHitCountAsync(queryHash string) {
	if queryHash == "" || r.db == nil {
		return
	}
	go func(hash string) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = r.db.Exec(bgCtx, `
			UPDATE ai_image_cache
			SET hit_count = hit_count + 1, last_used_at = NOW()
			WHERE query_hash = $1
		`, hash)
	}(queryHash)
}
