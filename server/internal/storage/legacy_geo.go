package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// checkLegacyGeo runs under the migration lock, before dropping any policy data.
// Only these exact modes were non-enforcing. A temporary bypass is not an opt-out.
func checkLegacyGeo(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT key,value FROM settings WHERE key IN ('geo_mode','runtime_options_v1')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return err
		}
		if key != "geo_mode" {
			var runtime map[string]any
			if json.Unmarshal([]byte(value), &runtime) != nil || runtime == nil {
				return errors.New("invalid runtime settings; repair them with the previous version before upgrading")
			}
			mode, ok := runtime["GEO_MODE"]
			if !ok {
				continue
			}
			value, _ = mode.(string)
		}
		if value != "off" && value != "observe" {
			return errors.New("legacy GeoIP policy may enforce access; migrate rules to an upstream ACL, then run geo-off with the previous version and clear GEO_MODE before upgrading")
		}
	}
	return rows.Err()
}
