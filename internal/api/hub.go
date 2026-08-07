package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// hubURL lists trending text-generation models on the Hub; the router's model
// list has no popularity signal, so this provides the ordering.
var hubURL = "https://huggingface.co/api/models?sort=trendingScore&direction=-1&limit=200&pipeline_tag=text-generation"

const trendingTTL = 24 * time.Hour

type trendingCache struct {
	FetchedAt time.Time `json:"fetched_at"`
	IDs       []string  `json:"ids"`
}

type hubModel struct {
	ID string `json:"id"`
}

// TrendingRank returns model ID → rank (0 = most trending), cached on disk in
// cacheDir with a 24h TTL. On network failure a stale cache is served
// silently; an error is returned only if there is no cache at all.
func TrendingRank(ctx context.Context, cacheDir string) (map[string]int, error) {
	cachePath := filepath.Join(cacheDir, "trending.json")

	var cached trendingCache
	haveCache := false
	if raw, err := os.ReadFile(cachePath); err == nil {
		if json.Unmarshal(raw, &cached) == nil && len(cached.IDs) > 0 {
			haveCache = true
		}
	}
	if haveCache && time.Since(cached.FetchedAt) < trendingTTL {
		return rankMap(cached.IDs), nil
	}

	ids, err := fetchTrending(ctx)
	if err != nil {
		if haveCache {
			return rankMap(cached.IDs), nil
		}
		return nil, err
	}

	if err := os.MkdirAll(cacheDir, 0o755); err == nil {
		raw, _ := json.Marshal(trendingCache{FetchedAt: time.Now(), IDs: ids})
		tmp := cachePath + ".tmp"
		if os.WriteFile(tmp, raw, 0o644) == nil {
			_ = os.Rename(tmp, cachePath)
		}
	}
	return rankMap(ids), nil
}

func fetchTrending(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub trending: unexpected status %s", resp.Status)
	}
	var models []hubModel
	if err := json.NewDecoder(resp.Body).Decode(&models); err != nil {
		return nil, fmt.Errorf("hub trending: %w", err)
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

func rankMap(ids []string) map[string]int {
	m := make(map[string]int, len(ids))
	for i, id := range ids {
		m[id] = i
	}
	return m
}
