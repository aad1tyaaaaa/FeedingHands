package donation

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Donation keeps the field names the frontend already reads (donation_tracking_id, status2, puniya_points).
type Donation struct {
	ID             int64     `json:"id"`
	TrackingID     string    `json:"donation_tracking_id"`
	Type           string    `json:"type"`
	FoodDetails    string    `json:"foodDetails"`
	Location       string    `json:"location"`
	Latitude       *float64  `json:"latitude"`
	Longitude      *float64  `json:"longitude"`
	Contact        string    `json:"contact"`
	Notes          string    `json:"notes"`
	Status         string    `json:"status"`
	StatusLabel    string    `json:"status2"`
	Points         int       `json:"puniya_points"`
	DonorID        *int64    `json:"donor_id"`
	DonorName      *string   `json:"donor_name"`
	OrganizationID *int64    `json:"organization_id"`
	NGOName        *string   `json:"ngo_name"`
	NGOAddress     *string   `json:"ngo_address"`
	NGOPhone       *string   `json:"ngo_phone"`
	NGOLatitude    *float64  `json:"ngo_latitude"`
	NGOLongitude   *float64  `json:"ngo_longitude"`
	VolunteerID    *int64    `json:"volunteer_id"`
	VolunteerName  *string   `json:"volunteer_name"`
	Freshness      *string   `json:"freshness"`            // label from the in-browser freshness check
	FreshnessConf  *float32  `json:"freshness_confidence"` // 0..1
	Photos         []int64   `json:"photos"`               // ids for GET /api/donations/{id}/photos/{photoId}
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Events         []Event   `json:"events,omitempty"`
}

// Event is one step on the tracking timeline.
type Event struct {
	Status    string    `json:"status"`
	Label     string    `json:"label"`
	Note      string    `json:"note"`
	ActorName *string   `json:"actor_name"`
	CreatedAt time.Time `json:"created_at"`
}

const selectDonation = `
	SELECT d.id, d.tracking_id, d.type, d.food_details, d.location, d.latitude, d.longitude, d.contact, d.notes,
	       d.status, d.status_label, d.points, d.donor_id, u.full_name,
	       d.organization_id, o.name, o.address, o.phone, o.latitude, o.longitude, d.volunteer_id, v.name,
	       d.freshness, d.freshness_confidence,
	       d.created_at, d.updated_at
	FROM donations d
	LEFT JOIN users u ON u.id = d.donor_id
	LEFT JOIN organizations o ON o.id = d.organization_id
	LEFT JOIN volunteers v ON v.id = d.volunteer_id`

func scan(row pgx.Row) (Donation, error) {
	d := Donation{Photos: []int64{}}
	err := row.Scan(&d.ID, &d.TrackingID, &d.Type, &d.FoodDetails, &d.Location, &d.Latitude, &d.Longitude,
		&d.Contact, &d.Notes, &d.Status, &d.StatusLabel, &d.Points, &d.DonorID, &d.DonorName,
		&d.OrganizationID, &d.NGOName, &d.NGOAddress, &d.NGOPhone, &d.NGOLatitude, &d.NGOLongitude, &d.VolunteerID, &d.VolunteerName,
		&d.Freshness, &d.FreshnessConf, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

// querier is satisfied by both the pool and a transaction, so reads work inside or outside one.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// attachPhotos loads photo IDs for all donations in a single query, avoiding per-row subqueries.
func attachPhotos(ctx context.Context, q querier, donations []Donation) error {
	if len(donations) == 0 {
		return nil
	}
	ids := make([]int64, len(donations))
	byID := make(map[int64]int, len(donations))
	for i := range donations {
		ids[i] = donations[i].ID
		byID[donations[i].ID] = i
	}
	rows, err := q.Query(ctx, `SELECT donation_id, id FROM donation_photos WHERE donation_id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var donationID, photoID int64
		if err := rows.Scan(&donationID, &photoID); err != nil {
			return err
		}
		if idx, ok := byID[donationID]; ok {
			donations[idx].Photos = append(donations[idx].Photos, photoID)
		}
	}
	return rows.Err()
}

// list returns up to limit donations matching every where clause (written with $n placeholders for args),
// newest first. Paging is keyset on id: pass the last id of one page as a "d.id < $n" clause for the next.
func list(ctx context.Context, q querier, where []string, args []any, limit int) ([]Donation, error) {
	sql := selectDonation
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := q.Query(ctx, sql+` ORDER BY d.id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	donations, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Donation, error) { return scan(row) })
	if err != nil {
		return nil, err
	}
	if err := attachPhotos(ctx, q, donations); err != nil {
		return nil, err
	}
	return donations, nil
}

// withEvents loads one donation (matched by column = value) together with its timeline.
func withEvents(ctx context.Context, q querier, column string, value any) (Donation, error) {
	d, err := scan(q.QueryRow(ctx, selectDonation+` WHERE d.`+column+` = $1`, value))
	if err != nil {
		return d, err
	}
	one := []Donation{d}
	if err := attachPhotos(ctx, q, one); err != nil {
		return d, err
	}
	d.Photos = one[0].Photos
	rows, err := q.Query(ctx, `
		SELECT e.status, e.label, e.note, u.full_name, e.created_at
		FROM donation_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE e.donation_id = $1 ORDER BY e.created_at, e.id`, d.ID)
	if err != nil {
		return d, err
	}
	d.Events, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) {
		var e Event
		err := row.Scan(&e.Status, &e.Label, &e.Note, &e.ActorName, &e.CreatedAt)
		return e, err
	})
	return d, err
}

func addEvent(ctx context.Context, tx pgx.Tx, donationID int64, status, label, note string, actor *int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO donation_events (donation_id, status, label, note, actor_id) VALUES ($1, $2, $3, $4, $5)`,
		donationID, status, label, note, actor)
	return err
}
