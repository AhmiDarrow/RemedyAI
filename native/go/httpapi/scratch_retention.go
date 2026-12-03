package httpapi

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// scratchMaxAge is how long something in a chat's scratch folder may lie
// untouched. Build output lands there and nothing else removes it: one chat
// held 1.6 GB.
const scratchMaxAge = 7 * 24 * time.Hour

var errScratchInUse = errors.New("in use")

// pruneScratch removes what nobody has touched for scratchMaxAge from each
// chat's scratch folder (<home>/sessions/<id>/tmp), one top-level entry at a
// time. An entry with a git repository anywhere in it stays: that can be work.
func pruneScratch(homeDir string, now time.Time) {
	home := ResolveHomeDir(homeDir)
	entries, err := filepath.Glob(filepath.Join(home, "sessions", "*", "tmp", "*"))
	if err != nil {
		return
	}
	removed := 0
	for _, entry := range entries {
		keep := filepath.WalkDir(entry, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err // what cannot be read is not judged stale
			}
			if d.Name() == ".git" {
				return errScratchInUse
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			arrived, err := secret.ArrivedAt(path)
			if err != nil {
				return err
			}
			if now.Sub(info.ModTime()) < scratchMaxAge || now.Sub(arrived) < scratchMaxAge {
				return errScratchInUse
			}
			return nil
		})
		if keep != nil {
			continue
		}
		if err := os.RemoveAll(entry); err != nil {
			log.Printf("scratch: %v", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		log.Printf("scratch: removed %d items untouched for a week", removed)
	}
}
