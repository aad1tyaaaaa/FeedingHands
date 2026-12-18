-- +goose Up
-- Composite and partial indexes for keyset-paginated dashboards, volunteer delivery counts, and stats.
CREATE INDEX IF NOT EXISTS donations_status_id_idx       ON donations (status, id DESC);
CREATE INDEX IF NOT EXISTS donations_donor_id_idx        ON donations (donor_id, id DESC);
CREATE INDEX IF NOT EXISTS donations_org_id_idx          ON donations (organization_id, id DESC);
CREATE INDEX IF NOT EXISTS donations_vol_id_idx          ON donations (volunteer_id, id DESC);
CREATE INDEX IF NOT EXISTS donations_vol_delivered_idx   ON donations (volunteer_id) WHERE status = 'delivered';
CREATE INDEX IF NOT EXISTS users_donor_points_idx        ON users (points DESC, id) WHERE role = 'donor' AND points > 0;
CREATE INDEX IF NOT EXISTS biogas_donations_donor_id_idx ON biogas_donations (donor_id, id DESC);
CREATE INDEX IF NOT EXISTS organizations_verified_created_idx
  ON organizations (created_at DESC) WHERE verification_status = 'verified';
CREATE INDEX IF NOT EXISTS organizations_verified_coords_idx
  ON organizations (id) WHERE verification_status = 'verified' AND latitude IS NOT NULL AND longitude IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS organizations_verified_coords_idx;
DROP INDEX IF EXISTS organizations_verified_created_idx;
DROP INDEX IF EXISTS biogas_donations_donor_id_idx;
DROP INDEX IF EXISTS users_donor_points_idx;
DROP INDEX IF EXISTS donations_vol_delivered_idx;
DROP INDEX IF EXISTS donations_vol_id_idx;
DROP INDEX IF EXISTS donations_org_id_idx;
DROP INDEX IF EXISTS donations_donor_id_idx;
DROP INDEX IF EXISTS donations_status_id_idx;
