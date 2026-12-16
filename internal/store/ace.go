package store

import (
	"encoding/json"
	"fmt"
)

// Variations have stable worker IDs but no remote batch record.
func (j *Job) AceCount() int {
	if j.Mode != "variations" {
		return 1
	}
	var in struct{ Count int }
	json.Unmarshal([]byte(j.AceInput), &in)
	return in.Count
}
func (j *Job) TakeID(index int) string {
	if j.Mode == "variations" {
		return fmt.Sprintf("%s-v%d", j.ID, index+1)
	}
	return j.ID
}

// Bring in-flight and recoverable jobs back after navigation without requiring
// a browser-stored job ID. Keep terminal failures out of the active controls.
func (s *Store) AceJobs(a Access) ([]string, error) {
	return queryStrings(s.db, `SELECT id FROM jobs WHERE `+ownedBy+` AND engine=? AND state NOT IN ('succeeded','stopped','cancelled','failed') ORDER BY state IN ('running','queued') DESC, updated_at DESC LIMIT 25`, a.UserID, a.Admin, EngineAce)
}

// DismissAceJob removes a finished or stuck Flash job record owned by the
// caller. Active jobs (queued or running) cannot be dismissed; stop or cancel
// those through their take controls. Saved takes keep their own songs rows.
func (s *Store) DismissAceJob(id string, a Access) error {
	return execAffecting(s.db, `DELETE FROM jobs WHERE id = ? AND engine = ? AND `+ownedBy+` AND state NOT IN ('queued','running','submitting','submitted')`, append([]any{id, EngineAce}, a.args()...)...)
}

func (s *Store) AceSongs(a Access, id string) ([]*Song, error) {
	rows, err := s.db.Query(`SELECT `+songCols+` FROM songs WHERE `+ownedBy+` AND engine=? AND (job_id=? OR job_id GLOB ?) ORDER BY job_id`, a.UserID, a.Admin, EngineAce, id, id+"-v[1-8]")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectSongs(rows)
}
