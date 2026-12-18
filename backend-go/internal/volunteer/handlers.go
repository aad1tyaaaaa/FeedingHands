// Package volunteer handles volunteer profiles.
package volunteer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"feedinghands/backend-go/internal/auth"
	"feedinghands/backend-go/internal/cache"
	"feedinghands/backend-go/internal/httpx"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const volunteerListCacheTTL = 30 * time.Second

// Volunteer is the volunteer's own view of their profile.
type Volunteer struct {
	ID         int64     `json:"id"`
	UserID     *int64    `json:"user_id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Phone      string    `json:"phone"`
	Address    string    `json:"address"`
	Deliveries int       `json:"deliveries"`
	CreatedAt  time.Time `json:"created_at"`
}

const cols = `v.id, v.user_id, v.name, v.email, v.phone, v.address,
	(SELECT count(*) FROM donations d WHERE d.volunteer_id = v.id AND d.status = 'delivered'), v.created_at`

func scan(row pgx.Row) (Volunteer, error) {
	var v Volunteer
	err := row.Scan(&v.ID, &v.UserID, &v.Name, &v.Email, &v.Phone, &v.Address, &v.Deliveries, &v.CreatedAt)
	return v, err
}

type Handler struct {
	DB        *pgxpool.Pool
	Tokens    *auth.Tokens
	listCache *cache.Store[string, []byte]
	cacheOnce sync.Once
}

func (h *Handler) Register(mux *http.ServeMux) {
	vol := func(next http.HandlerFunc) http.HandlerFunc { return h.Tokens.RequireRole("volunteer", next) }
	mux.HandleFunc("GET /api/volunteers", h.list)
	mux.HandleFunc("GET /api/volunteers/me", vol(h.getMine))
	mux.HandleFunc("PUT /api/volunteers/me", vol(h.saveMine))
	mux.HandleFunc("POST /api/volunteers", vol(h.saveMine)) // the VolunteerForm; same as PUT /me
}

func (h *Handler) volCache() *cache.Store[string, []byte] {
	h.cacheOnce.Do(func() {
		h.listCache = cache.New[string, []byte](volunteerListCacheTTL, 1)
	})
	return h.listCache
}

// InvalidateList clears the cached public volunteer list.
func (h *Handler) InvalidateList() {
	if h != nil {
		h.volCache().Delete("list")
	}
}

// list is the public "know your volunteers" wall: names and impact only, never contact details.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	payload, err := h.volCache().GetOrLoad("list", func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rows, err := h.DB.Query(ctx, `
			SELECT v.id, v.name, COALESCE(dc.cnt, 0), v.created_at
			FROM volunteers v
			LEFT JOIN (
				SELECT volunteer_id, count(*) AS cnt
				FROM donations
				WHERE status = 'delivered' AND volunteer_id IS NOT NULL
				GROUP BY volunteer_id
			) dc ON dc.volunteer_id = v.id
			ORDER BY v.created_at DESC`)
		if err != nil {
			return nil, err
		}
		type public struct {
			ID         int64     `json:"id"`
			Name       string    `json:"name"`
			Deliveries int       `json:"deliveries"`
			CreatedAt  time.Time `json:"created_at"`
		}
		out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (public, error) {
			var p public
			return p, row.Scan(&p.ID, &p.Name, &p.Deliveries, &p.CreatedAt)
		})
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"volunteers": out})
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=30")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (h *Handler) getMine(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	v, err := scan(h.DB.QueryRow(r.Context(), `SELECT `+cols+` FROM volunteers v WHERE v.user_id = $1`, u.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "No volunteer profile yet")
		return
	}
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"volunteer": v})
}

func (h *Handler) saveMine(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Phone   string `json:"phone"`
		Address string `json:"address"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	in.Name, in.Phone, in.Address = strings.TrimSpace(in.Name), strings.TrimSpace(in.Phone), strings.TrimSpace(in.Address)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case in.Name == "":
		httpx.Error(w, http.StatusBadRequest, "Name is required")
		return
	case len(in.Name) > 200 || len(in.Email) > 254 || len(in.Phone) > 30 || len(in.Address) > 500:
		httpx.Error(w, http.StatusBadRequest, "One of the fields is too long")
		return
	case in.Email != "" && !httpx.ValidEmail(in.Email):
		httpx.Error(w, http.StatusBadRequest, "Email address is not valid")
		return
	}

	u, _ := auth.FromContext(r.Context())
	var id int64
	err := h.DB.QueryRow(r.Context(), `
		INSERT INTO volunteers (user_id, name, email, phone, address) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id) DO UPDATE SET
			name = EXCLUDED.name, email = EXCLUDED.email, phone = EXCLUDED.phone, address = EXCLUDED.address, updated_at = now()
		RETURNING id`, u.ID, in.Name, in.Email, in.Phone, in.Address).Scan(&id)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	v, err := scan(h.DB.QueryRow(r.Context(), `SELECT `+cols+` FROM volunteers v WHERE v.id = $1`, id))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	h.InvalidateList()
	httpx.JSON(w, http.StatusOK, map[string]any{"message": "Volunteer profile saved", "volunteer": v})
}
