package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"
)

// The archive (#103): sessions removed with x, and the conversations R
// replaced, kept so they can be brought back (archiveui.go has the view).
//
// It's archive.json in the data folder. Only the main instance reads and
// writes it, as with sessions.json (instance.go); a temporary window has
// no archive, and its x removes for good.
//
// Each row is a session as it was saved in sessions.json, so un-archiving
// brings back everything sessions.json has: name, color, group, cost,
// folder, worktree and the Claude conversation to resume.
//
//   - A removed session keeps its deckhand ID. Its folder under sessions\
//     (its saved output) is kept, and its notes are in notes\archive\
//     (pad.go), by the file name in the row.
//   - A conversation R replaced gets a new deckhand ID, with the old
//     conversation's Claude ID. R moves the saved output to the new ID's
//     folder; the notes stay with the entry. OriginalID names the entry it
//     came from, so un-archiving puts it right below that entry.
//
// Deleting a row removes deckhand's copy only: the row, its folder under
// sessions\ and its archived notes. Claude's transcript is left for
// Claude's own cleanup.

func archivePath() string { return filepath.Join(dataDir(), "archive.json") }

// archiveOldAge is how long ago a row was archived for D to delete it.
const archiveOldAge = 30 * 24 * time.Hour

// archiveEntry is one row of the archive.
type archiveEntry struct {
	Archived time.Time `json:"archived"`
	// Replaced is a conversation R replaced; OriginalID is the deckhand ID
	// of the entry it was replaced in.
	Replaced   bool   `json:"replaced,omitempty"`
	OriginalID string `json:"original_id,omitempty"`
	// Notes is the file name of its notes in notes\archive\, if it has any.
	Notes string `json:"notes,omitempty"`
	// Session is the entry as it was when it was archived. Its ID is the
	// row's ID.
	Session *Session `json:"session"`

	extra extraFields // fields this build doesn't know, kept (store.go)
}

// archiveFile is archive.json.
type archiveFile struct {
	Entries []*archiveEntry `json:"entries"`
	// ImportedPrevious is set once the conversations R replaced before
	// the archive existed (sessions.json's previous_session_ids) have been
	// added as rows, so deleting them doesn't bring them back.
	ImportedPrevious bool `json:"imported_previous,omitempty"`

	extra extraFields
}

type (
	archiveEntryJSON archiveEntry
	archiveFileJSON  archiveFile
)

var (
	archiveEntryKeys = jsonKeys(reflect.TypeOf(archiveEntryJSON{}))
	archiveFileKeys  = jsonKeys(reflect.TypeOf(archiveFileJSON{}))
)

func (e *archiveEntry) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*archiveEntryJSON)(e)); err != nil {
		return err
	}
	e.extra = unknownFields(data, archiveEntryKeys)
	return nil
}

func (e *archiveEntry) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal((*archiveEntryJSON)(e))
	if err != nil {
		return nil, err
	}
	return withExtra(data, e.extra)
}

func (f *archiveFile) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*archiveFileJSON)(f)); err != nil {
		return err
	}
	f.extra = unknownFields(data, archiveFileKeys)
	return nil
}

func (f *archiveFile) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal((*archiveFileJSON)(f))
	if err != nil {
		return nil, err
	}
	return withExtra(data, f.extra)
}

// ID is the row's ID: its session's deckhand ID.
func (e *archiveEntry) ID() string { return e.Session.ID }

// readArchiveFile reads archive.json. found is false when there's none.
// Rows without a session this build can use are dropped.
func readArchiveFile() (f *archiveFile, found bool, err error) {
	f = &archiveFile{}
	data, err := os.ReadFile(archivePath())
	if errors.Is(err, os.ErrNotExist) {
		return f, false, nil
	}
	if err != nil {
		return f, false, err
	}
	if err := json.Unmarshal(data, f); err != nil {
		return &archiveFile{}, true, err
	}
	f.Entries = slices.DeleteFunc(f.Entries, func(e *archiveEntry) bool {
		return e == nil || e.Session == nil || !validID(e.Session.ID)
	})
	return f, true, nil
}

// writeArchiveFile writes archive.json atomically, through a temporary file
// and a rename, as sessions.json is.
func writeArchiveFile(f *archiveFile) error {
	if f.Entries == nil {
		f.Entries = []*archiveEntry{}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		return err
	}
	tmp := archivePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, archivePath())
}

// The store ---------------------------------------------------------------------

// add puts a row in the archive. A row with the same ID is replaced.
func (f *archiveFile) add(e *archiveEntry) {
	f.Entries = slices.DeleteFunc(f.Entries, func(o *archiveEntry) bool { return o.ID() == e.ID() })
	f.Entries = append(f.Entries, e)
}

// find is the row with the ID, or nil.
func (f *archiveFile) find(id string) *archiveEntry {
	for _, e := range f.Entries {
		if e.ID() == id {
			return e
		}
	}
	return nil
}

// take removes the row with the ID and returns it, to un-archive it; nil
// when there's none.
func (f *archiveFile) take(id string) *archiveEntry {
	i := slices.IndexFunc(f.Entries, func(e *archiveEntry) bool { return e.ID() == id })
	if i < 0 {
		return nil
	}
	e := f.Entries[i]
	f.Entries = slices.Delete(f.Entries, i, i+1)
	return e
}

// remove deletes the row with the ID, returning it (nil when there's none).
// Its files are the caller's (deleteArchiveFiles).
func (f *archiveFile) remove(id string) *archiveEntry { return f.take(id) }

// removeOld deletes the rows archived more than age before now and returns
// them. Rows keep reports (a row being un-archived) stay; keep may be nil.
func (f *archiveFile) removeOld(now time.Time, age time.Duration, keep func(*archiveEntry) bool) []*archiveEntry {
	var gone []*archiveEntry
	f.Entries = slices.DeleteFunc(f.Entries, func(e *archiveEntry) bool {
		if now.Sub(e.Archived) > age && (keep == nil || !keep(e)) {
			gone = append(gone, e)
			return true
		}
		return false
	})
	return gone
}

// countOld is how many rows removeOld would delete.
func (f *archiveFile) countOld(now time.Time, age time.Duration, keep func(*archiveEntry) bool) int {
	n := 0
	for _, e := range f.Entries {
		if now.Sub(e.Archived) > age && (keep == nil || !keep(e)) {
			n++
		}
	}
	return n
}

// removeAll deletes every row but those keep reports (keep may be nil) and
// returns them.
func (f *archiveFile) removeAll(keep func(*archiveEntry) bool) []*archiveEntry {
	var gone []*archiveEntry
	f.Entries = slices.DeleteFunc(f.Entries, func(e *archiveEntry) bool {
		if keep == nil || !keep(e) {
			gone = append(gone, e)
			return true
		}
		return false
	})
	return gone
}

// newest is the rows, most recently archived first.
func (f *archiveFile) newest() []*archiveEntry {
	out := slices.Clone(f.Entries)
	slices.SortStableFunc(out, func(a, b *archiveEntry) int { return b.Archived.Compare(a.Archived) })
	return out
}

// deleteArchiveFiles removes deckhand's copy of a deleted row: its folder
// under sessions\ (the saved output) and its archived notes. inUse reports
// an ID a session in the list has, whose folder is left alone.
func deleteArchiveFiles(e *archiveEntry, inUse func(string) bool) {
	if id := e.ID(); validID(id) && !inUse(id) {
		removeSessionFiles(id)
	}
	if e.Notes != "" && filepath.Base(e.Notes) == e.Notes {
		_ = os.Remove(filepath.Join(notesDir(), "archive", e.Notes))
	}
}

// Rows from sessions ------------------------------------------------------------

// cloneSession copies a session's saved fields, through JSON as
// sessions.json has them. The caller doesn't hold s.mu.
func cloneSession(s *Session) (*Session, error) {
	s.mu.Lock()
	data, err := json.Marshal(s)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var c *Session
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return c, nil
}

// removedEntry is the row for a session x removes. notes is the file name
// its notes were archived under, or "".
func removedEntry(s *Session, notes string, now time.Time) (*archiveEntry, error) {
	c, err := cloneSession(s)
	if err != nil {
		return nil, err
	}
	c.Restored, c.RestoreNote = false, ""
	return &archiveEntry{Archived: now, Notes: notes, Session: c}, nil
}

// replacedEntry is the row for the conversation claudeID that R replaced
// in s, with a new deckhand ID. The caller holds nothing; s isn't running.
func replacedEntry(s *Session, claudeID, transcript string, now time.Time) (*archiveEntry, error) {
	c, err := cloneSession(s)
	if err != nil {
		return nil, err
	}
	c.ID = uuid.NewString()
	c.ClaudeSessionID = claudeID
	c.TranscriptPath = transcript
	c.Started = true
	c.PreviousSessionIDs = nil
	c.PadOpen = false
	c.Restored, c.RestoreNote = false, ""
	return &archiveEntry{Archived: now, Replaced: true, OriginalID: s.ID, Session: c}, nil
}

// importPrevious adds a row for each conversation R replaced before the
// archive existed (previous_session_ids), once. Their cost and the name
// they had aren't known, so they get the entry's name and no cost; the
// time they were archived is their transcript's last change, or now when
// it's gone. It reports whether it added any.
func (f *archiveFile) importPrevious(sessions []*Session, now time.Time) bool {
	if f.ImportedPrevious {
		return false
	}
	f.ImportedPrevious = true
	added := false
	for _, s := range sessions {
		s.mu.Lock()
		prev := slices.Clone(s.PreviousSessionIDs)
		s.mu.Unlock()
		for _, id := range prev {
			if id == "" || slices.ContainsFunc(f.Entries, func(e *archiveEntry) bool {
				return e.Replaced && e.Session.ClaudeSessionID == id
			}) {
				continue
			}
			e, err := replacedEntry(s, id, "", now)
			if err != nil {
				continue
			}
			e.Session.Cost = nil
			e.Session.Name, e.Session.NameSource = e.Session.freshNameLocked(), nameFolder
			if fi, err := os.Stat(e.Session.transcriptPathLocked()); err == nil {
				e.Archived = fi.ModTime()
			}
			f.add(e)
			added = true
		}
	}
	return added
}

// transcriptGone reports whether the row is a Claude conversation whose
// transcript Claude has already deleted.
func (e *archiveEntry) transcriptGone() bool {
	s := e.Session
	if a, ok := s.agent(); !ok || !a.Claude || !s.Started {
		return false
	}
	p := s.transcriptPathLocked()
	if p == "" {
		return true
	}
	_, err := os.Stat(p)
	return errors.Is(err, os.ErrNotExist)
}
