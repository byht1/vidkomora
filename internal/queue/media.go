package queue

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode"
)

func (m *Manager) decodeMedia(data string) (*Media, error) {
	var x Media
	if err := json.Unmarshal([]byte(data), &x); err != nil {
		return nil, err
	}
	_, err := m.Library.Stat(x.Path)
	x.Missing = errors.Is(err, fs.ErrNotExist)
	return &x, nil
}

// MediaByID returns one library entry.
func (m *Manager) MediaByID(user int64, id string) (*Media, error) {
	var data string
	err := m.DB.QueryRow("SELECT data FROM media WHERE id=? AND user_id=?", id, user).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return m.decodeMedia(data)
}

// match turns free text into an FTS5 query of word prefixes.
func match(q string) string {
	var w []string
	for _, f := range strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) }) {
		w = append(w, `"`+f+`"*`)
	}
	return strings.Join(w, " ")
}

// Search lists library entries, newest first.
func (m *Manager) Search(user int64, q string, limit, offset int) ([]*Media, int, error) {
	where, args := "user_id=?", []any{user}
	if q = strings.TrimSpace(q); q != "" {
		fts := match(q)
		if fts == "" {
			return []*Media{}, 0, nil
		}
		where += " AND id IN (SELECT id FROM media_fts WHERE media_fts MATCH ?)"
		args = append(args, fts)
	}
	var total int
	if err := m.DB.QueryRow("SELECT count(*) FROM media WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := m.DB.Query("SELECT data FROM media WHERE "+where+" ORDER BY created_at DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*Media{}
	for rows.Next() {
		var d string
		if err = rows.Scan(&d); err != nil {
			return nil, 0, err
		}
		x, err := m.decodeMedia(d)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, x)
	}
	return out, total, rows.Err()
}

// DeleteMedia removes an entry and, when asked, its files.
func (m *Manager) DeleteMedia(user int64, id string, files bool) error {
	x, err := m.MediaByID(user, id)
	if err != nil {
		return err
	}
	if files {
		for _, p := range append(x.Subtitles, x.Path) {
			if err = m.Library.Remove(p); err != nil {
				return err
			}
		}
	}
	if _, err = m.DB.Exec("DELETE FROM media_fts WHERE id=?", id); err != nil {
		return err
	}
	if _, err = m.DB.Exec("DELETE FROM media WHERE id=?", id); err != nil {
		return err
	}
	_ = os.Remove(m.Thumb("m-" + id))
	m.emit(user, "media_removed", map[string]string{"id": id})
	return nil
}
