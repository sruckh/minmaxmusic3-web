package store

import (
	"database/sql"
	"encoding/json"
	"errors"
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

// DeleteAceJob completely removes a finished or stuck Flash run owned by the
// caller: its job row, any songs it saved, and returns the saved file paths so
// the server can unlink them. Active jobs (queued or running) cannot be
// deleted; stop or cancel those through their take controls.
func (s *Store) DeleteAceJob(id string, a Access) ([]string, error) {
	var paths []string
	err := s.withTx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT `+songCols+` FROM songs WHERE `+ownedBy+` AND engine=? AND (job_id=? OR job_id GLOB ?) ORDER BY job_id`,
			append(append([]any{}, a.args()...), EngineAce, id, id+"-v[1-8]")...)
		if err != nil {
			return err
		}
		songs, err := collectSongs(rows)
		if err != nil {
			return err
		}
		for _, g := range songs {
			for _, p := range []string{g.AudioPath, g.MasterPath, g.MetadataPath} {
				if p != "" {
					paths = append(paths, p)
				}
			}
		}
		if _, err := tx.Exec(`DELETE FROM songs WHERE `+ownedBy+` AND engine=? AND (job_id=? OR job_id GLOB ?)`,
			append(append([]any{}, a.args()...), EngineAce, id, id+"-v[1-8]")...); err != nil {
			return err
		}
		return execAffecting(tx, `DELETE FROM jobs WHERE id = ? AND engine = ? AND `+ownedBy+` AND state NOT IN ('queued','running','submitting','submitted')`,
			append([]any{id, EngineAce}, a.args()...)...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return paths, nil
}

func (s *Store) AceSongs(a Access, id string) ([]*Song, error) {
	rows, err := s.db.Query(`SELECT `+songCols+` FROM songs WHERE `+ownedBy+` AND engine=? AND (job_id=? OR job_id GLOB ?) ORDER BY job_id`, a.UserID, a.Admin, EngineAce, id, id+"-v[1-8]")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectSongs(rows)
}
