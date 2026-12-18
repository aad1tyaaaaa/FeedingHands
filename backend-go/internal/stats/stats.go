// Package stats serves platform-wide aggregates for dashboards and forecasts. No personal data except
// the first names of top donors, which the Food Heroes page celebrates.
package stats

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"feedinghands/backend-go/internal/cache"
	"feedinghands/backend-go/internal/httpx"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const statsCacheTTL = 30 * time.Second

type Handler struct {
	DB    *pgxpool.Pool
	cache *cache.Store[string, []byte]
	once  sync.Once
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/stats", h.get)
}

func (h *Handler) store() *cache.Store[string, []byte] {
	h.once.Do(func() {
		h.cache = cache.New[string, []byte](statsCacheTTL, 1)
	})
	return h.cache
}

type week struct {
	Week      string `json:"week"` // Monday, YYYY-MM-DD
	Donations int    `json:"donations"`
	Delivered int    `json:"delivered"`
}

type count struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type hero struct {
	Name   string `json:"name"`
	Points int    `json:"points"`
}

type totals struct {
	Donations       int   `json:"donations"`
	Delivered       int   `json:"delivered"`
	Active          int   `json:"active"`
	Cancelled       int   `json:"cancelled"`
	Donors          int   `json:"donors"`
	Volunteers      int   `json:"volunteers"`
	Organizations   int   `json:"organizations"`
	BiogasPickups   int   `json:"biogas_pickups"`
	BiogasCollected int   `json:"biogas_collected"`
	RaisedRupees    int64 `json:"raisedRupees"` // paid online donations
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	payload, err := h.store().GetOrLoad("stats", h.loadJSON)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=30")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (h *Handler) loadJSON() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var (
		t      totals
		weeks  []week
		byType []count
		heroes []hero
		errs   [4]error
		wg     sync.WaitGroup
	)
	wg.Add(4)

	go func() {
		defer wg.Done()
		errs[0] = h.DB.QueryRow(ctx, `
			WITH d AS (
				SELECT
					count(*) AS total,
					count(*) FILTER (WHERE status = 'delivered') AS delivered,
					count(*) FILTER (WHERE status NOT IN ('delivered', 'cancelled')) AS active,
					count(*) FILTER (WHERE status = 'cancelled') AS cancelled
				FROM donations
			),
			b AS (
				SELECT
					count(*) AS total,
					count(*) FILTER (WHERE status = 'collected') AS collected
				FROM biogas_donations
			)
			SELECT
				d.total, d.delivered, d.active, d.cancelled,
				(SELECT count(*) FROM users WHERE role = 'donor'),
				(SELECT count(*) FROM volunteers),
				(SELECT count(*) FROM organizations),
				b.total, b.collected,
				(SELECT (COALESCE(sum(amount_paise), 0) / 100)::bigint FROM payments WHERE status = 'paid')
			FROM d, b`,
		).Scan(&t.Donations, &t.Delivered, &t.Active, &t.Cancelled, &t.Donors, &t.Volunteers, &t.Organizations,
			&t.BiogasPickups, &t.BiogasCollected, &t.RaisedRupees)
	}()

	go func() {
		defer wg.Done()
		// The last 12 weeks, zero-filled so charts and forecasts get an unbroken series.
		// Filtering d.created_at lets Postgres use donations_created_at_idx.
		weeks, errs[1] = collect(ctx, h.DB, `
			SELECT to_char(g.week, 'YYYY-MM-DD'),
			       count(d.id),
			       count(d.id) FILTER (WHERE d.status = 'delivered')
			FROM generate_series(date_trunc('week', now()) - interval '11 weeks', date_trunc('week', now()), interval '1 week') AS g(week)
			LEFT JOIN donations d
			  ON d.created_at >= date_trunc('week', now()) - interval '11 weeks'
			 AND date_trunc('week', d.created_at) = g.week
			GROUP BY g.week ORDER BY g.week`,
			func(row pgx.CollectableRow) (week, error) {
				var x week
				return x, row.Scan(&x.Week, &x.Donations, &x.Delivered)
			})
	}()

	go func() {
		defer wg.Done()
		byType, errs[2] = collect(ctx, h.DB, `
			SELECT type, count(*) FROM donations GROUP BY type ORDER BY count(*) DESC LIMIT 10`,
			func(row pgx.CollectableRow) (count, error) {
				var x count
				return x, row.Scan(&x.Label, &x.Count)
			})
	}()

	go func() {
		defer wg.Done()
		heroes, errs[3] = collect(ctx, h.DB, `
			SELECT split_part(full_name, ' ', 1), points FROM users
			WHERE role = 'donor' AND points > 0 ORDER BY points DESC, id LIMIT 10`,
			func(row pgx.CollectableRow) (hero, error) {
				var x hero
				return x, row.Scan(&x.Name, &x.Points)
			})
	}()

	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	return json.Marshal(map[string]any{
		"totals":     t,
		"weekly":     weeks,
		"by_type":    byType,
		"top_donors": heroes,
	})
}

func collect[T any](ctx context.Context, db *pgxpool.Pool, sql string, fn pgx.RowToFunc[T]) ([]T, error) {
	rows, err := db.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, fn)
}
