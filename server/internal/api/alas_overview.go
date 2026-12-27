package api

import "github.com/Ange-Katrina/ScrcpyGate/server/internal/notification"

// alasEditorChoices reads stored view grants, not a users × devices matrix or
// effective access. Disabled devices and inactive users still need maintenance.
func (s *Server) alasEditorChoices(users []M) ([]M, error) {
	rows, err := s.db.Query(`SELECT d.id,d.name,d.address,d.enabled,coalesce(p.username,'')
 FROM devices d LEFT JOIN user_devices p ON p.device_id=d.id AND p.can_view=1
 ORDER BY d.name,d.id,p.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []M{}
	grants := make(map[string][]string)
	var last, public string
	for rows.Next() {
		var id, name, address, username string
		var enabled bool
		if err := rows.Scan(&id, &name, &address, &enabled, &username); err != nil {
			return nil, err
		}
		if id != last || len(devices) == 0 {
			last, public = id, s.db.PublicID(id)
			st := s.devices.Status(id)
			if !enabled {
				st.State, st.Checked = "disabled", nil
			}
			devices = append(devices, M{"device_id": public, "name": notification.Label(name, address, id),
				"enabled": enabled, "adb_state": st.State, "last_checked_at": st.Checked})
		}
		if username != "" {
			grants[username] = append(grants[username], public)
		}
	}
	for i, u := range users {
		ids := grants[u["username"].(string)]
		if ids == nil || u["role"] == "admin" {
			ids = []string{}
		}
		users[i] = M{"username": u["username"], "role": u["role"], "is_active": u["is_active"],
			"expires_at": u["expires_at"], "expiration_state": u["expiration_state"],
			"remaining_seconds": u["remaining_seconds"], "device_ids": ids}
	}
	return devices, rows.Err()
}
