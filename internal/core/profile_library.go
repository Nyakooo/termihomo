package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Nyakooo/termihomo/internal/i18n"
)

func (m Manager) libraryDir() string {
	return filepath.Join(m.Paths.Config, "profiles")
}

func (m Manager) libraryIDs() ([]string, error) {
	entries, err := os.ReadDir(m.libraryDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		id := entry.Name()
		if len(id) == 32 {
			if _, err := hex.DecodeString(id); err == nil {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

const invalidProfile = i18n.Message("cannot read the saved profile")

func (m Manager) libraryProfile(id string) (profile, error) {
	if _, err := hex.DecodeString(id); len(id) != 32 || err != nil {
		return profile{}, i18n.Message("Profile no longer exists")
	}
	item, err := readProfileAt(filepath.Join(m.libraryDir(), id))
	if err == nil && item.ID != id {
		return profile{}, invalidProfile
	}
	return item, err
}

func (m Manager) findProfile(id string) (profile, bool, error) {
	current, err := m.readProfile()
	if err != nil || current.ID == id {
		return current, true, err
	}
	item, err := m.libraryProfile(id)
	if errors.Is(err, os.ErrNotExist) {
		err = i18n.Message("Profile no longer exists")
	}
	return item, false, err
}

func (m Manager) DeleteBrokenProfile(id string) error {
	return m.withLock(func() error {
		_, active, err := m.findProfile(id)
		if active || !errors.Is(err, invalidProfile) {
			return i18n.Message("Profile changed during the update. Run the command again.")
		}
		return os.Remove(filepath.Join(m.libraryDir(), id))
	})
}

func (m Manager) UpdateSavedProfile(ctx context.Context, id string) error {
	item, active, err := m.findProfile(id)
	if err != nil {
		return err
	}
	if item.URL == "" {
		return i18n.Message("no subscription is configured")
	}
	return m.updateSavedProfile(ctx, item, active)
}

func (m Manager) updateSavedProfile(ctx context.Context, item profile, active bool) error {
	next, err := downloadSubscription(ctx, item.URL, item.Name, item.CustomName)
	if err != nil {
		return err
	}
	next.ID, next.Schedule, next.Added = item.ID, item.Schedule, item.addedAt()
	return m.updateProfileCandidate(ctx, item, next, active)
}

// Validate outside the instance lock and commit only if the source profile and
// tool settings still match the snapshots used for validation.
func (m Manager) updateProfileCandidate(ctx context.Context, item, next profile, active bool) error {
	next.CustomRules = slices.Clone(item.CustomRules)
	if err := m.Paths.Ensure(); err != nil {
		return err
	}
	settings, err := m.validateProfileCandidate(ctx, next)
	if err != nil {
		return err
	}
	return m.withLock(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, isActive, err := m.findProfile(item.ID)
		if err != nil {
			return err
		}
		if isActive != active || !reflect.DeepEqual(current, item) {
			return i18n.Message("Profile changed during the update. Run the command again.")
		}
		currentSettings, err := m.readToolSettings()
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(settings, currentSettings) {
			return i18n.Message("Settings changed during the update. Run the command again.")
		}
		if active {
			return m.commitDownloadedProfile(ctx, next)
		}
		reportProfileProgress(ctx, "Saving profile")
		return m.saveValidatedProfile(next)
	})
}

func (m Manager) validateProfileCandidate(ctx context.Context, next profile) (map[string]any, error) {
	settings, err := m.readToolSettings()
	if err != nil {
		return nil, err
	}
	candidate, err := renderProfileWithSettings(next, validationInstance(), settings)
	if err != nil {
		return nil, err
	}
	if err := m.validateConfig(ctx, candidate); err != nil {
		return nil, err
	}
	return settings, nil
}

func (m Manager) DeleteProfile(ctx context.Context, id string) error {
	return m.withLock(func() error {
		item, active, err := m.findProfile(id)
		if err != nil {
			return err
		}
		if item.Source == "" {
			return i18n.Message("Profile no longer exists")
		}
		if active {
			ids, err := m.libraryIDs()
			if err != nil {
				return err
			}
			var replacement profile
			for _, other := range ids {
				if other == id {
					continue
				}
				candidate, err := m.libraryProfile(other)
				if errors.Is(err, invalidProfile) || errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				replacement = candidate
				break
			}
			if err := m.applyProfile(ctx, replacement); err != nil {
				return err
			}
		}
		if id == "" {
			return nil
		}
		err = os.Remove(filepath.Join(m.libraryDir(), id))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

func (p ProfileInfo) addedAt() time.Time {
	if p.Added.IsZero() {
		return p.Updated
	}
	return p.Added
}

type profileSummary struct {
	file os.FileInfo
	info ProfileInfo
}

type profileSummaryCache struct {
	mu    sync.Mutex
	files map[string]profileSummary
}

func (m Manager) ProfileLibrary() (ProfileInfo, []ProfileInfo, error) {
	cache := m.profileSummaries
	if cache != nil {
		cache.mu.Lock()
		defer cache.mu.Unlock()
	}
	var fresh map[string]profileSummary
	if cache != nil {
		fresh = make(map[string]profileSummary, len(cache.files))
	}
	read := func(path string) (ProfileInfo, error) {
		handle, err := os.Open(path)
		if err != nil {
			return ProfileInfo{}, err
		}
		defer handle.Close()
		file, err := handle.Stat()
		if err != nil {
			return ProfileInfo{}, err
		}
		if cache != nil {
			item, ok := cache.files[path]
			if ok && os.SameFile(item.file, file) && item.file.Size() == file.Size() &&
				item.file.ModTime().Equal(file.ModTime()) {
				fresh[path] = item
				return item.info, nil
			}
		}
		item, err := decodeSavedProfile(handle)
		if err != nil {
			return ProfileInfo{}, err
		}
		info := item.summary()
		if cache != nil {
			fresh[path] = profileSummary{file, info}
		}
		return info, nil
	}

	current, err := read(m.profilePath())
	var warning error
	if errors.Is(err, invalidProfile) {
		warning = i18n.Message("Active profile damaged. Switch profiles or import a replacement.")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ProfileInfo{}, nil, err
	}
	ids, err := m.libraryIDs()
	if err != nil {
		return current, nil, err
	}
	var result []ProfileInfo
	if current.Source != "" {
		card := current
		card.Active = true
		result = append(result, card)
	}
	for _, id := range ids {
		if id == current.ID {
			continue
		}
		item, err := read(filepath.Join(m.libraryDir(), id))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if errors.Is(err, invalidProfile) || (err == nil && item.ID != id) {
			item = ProfileInfo{ID: id, Name: id[:8], Invalid: true}
		} else if err != nil {
			return current, nil, err
		}
		result = append(result, item)
	}
	if cache != nil {
		cache.files = fresh
	}

	sort.Slice(result, func(i, j int) bool {
		left, right := result[i].addedAt(), result[j].addedAt()
		if left.Equal(right) {
			return result[i].ID < result[j].ID
		}
		return left.Before(right)
	})
	return current, result, warning
}

func (m Manager) saveLibraryProfile(item profile) error {
	if err := os.MkdirAll(m.libraryDir(), 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(m.libraryDir(), item.ID), body)
}

// Called under the instance lock only for explicit imports and switches.
func (m Manager) profileForReplacement() (profile, error) {
	current, err := m.readProfile()
	if !errors.Is(err, invalidProfile) {
		return current, err
	}
	raw, err := os.ReadFile(m.profilePath())
	if err != nil {
		return profile{}, err
	}
	digest := sha256.Sum256(raw)
	backup := m.profilePath() + ".damaged-" + hex.EncodeToString(digest[:8])
	return profile{}, atomicWrite(backup, raw)
}

func (m Manager) AddProfile(ctx context.Context, source, name string, local bool) error {
	if local && strings.HasPrefix(source, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			source = filepath.Join(home, source[2:])
		}
	}
	if err := m.Install(ctx); err != nil {
		return err
	}
	var next profile
	var err error
	if local {
		reportProfileProgress(ctx, "Reading profile")
		next, err = loadProfileFile(source, name)
	} else {
		next, err = downloadSubscription(ctx, source, "", name)
	}
	if err != nil {
		return err
	}
	settings, err := m.validateProfileCandidate(ctx, next)
	if err != nil {
		return err
	}
	// Download and validation must not hold the instance lock: other interfaces
	// must remain able to stop or inspect the current instance during a slow import.
	return m.withLock(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		currentSettings, err := m.readToolSettings()
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(settings, currentSettings) {
			return i18n.Message("Settings changed during the update. Run the command again.")
		}
		current, err := m.profileForReplacement()
		if err != nil {
			return err
		}
		var id [16]byte
		rand.Read(id[:])
		next.ID = hex.EncodeToString(id[:])
		if current.Source == "" {
			return m.commitDownloadedProfile(ctx, next)
		}
		reportProfileProgress(ctx, "Saving profile")
		return m.saveValidatedProfile(next)
	})
}

func (m Manager) saveValidatedProfile(next profile) error {
	next.Updated = time.Now()
	if next.Added.IsZero() {
		next.Added = next.Updated
	}
	next.Nodes = countProfileNodes(next.YAML)
	return m.saveLibraryProfile(next)
}

func (m Manager) ActivateProfile(ctx context.Context, id string) error {
	return m.withLock(func() error {
		current, err := m.profileForReplacement()
		if err != nil || id == current.ID {
			return err
		}
		item, err := m.libraryProfile(id)
		if errors.Is(err, os.ErrNotExist) {
			return i18n.Message("Profile no longer exists")
		}
		if err != nil {
			return err
		}
		if current.Source != "" {
			if current.ID == "" {
				var id [16]byte
				rand.Read(id[:])
				current.ID = hex.EncodeToString(id[:])
				body, err := json.Marshal(current)
				if err != nil {
					return err
				}
				if err := atomicWrite(m.profilePath(), body); err != nil {
					return err
				}
			}
			if err := m.saveLibraryProfile(current); err != nil {
				return err
			}
		}
		return m.applyProfile(ctx, item)
	})
}

// A nil selection is a manual refresh of every subscription.
func (m Manager) UpdateProfiles(ctx context.Context, due map[string]bool) (updated int, failures map[string]error, err error) {
	current, err := m.readProfile()
	if err != nil {
		return 0, nil, err
	}
	ids, err := m.libraryIDs()
	if err != nil {
		return 0, nil, err
	}
	failures = make(map[string]error)
	for index, id := range append([]string{current.ID}, ids...) {
		if ctx.Err() != nil {
			break
		}
		if due != nil && !due[id] {
			continue
		}
		item := current
		if index > 0 {
			if id == current.ID {
				continue
			}
			item, err = m.libraryProfile(id)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				failures[id] = err
				continue
			}
		}
		if item.URL == "" || (due != nil && !item.UpdateDue(time.Now())) {
			continue
		}
		itemCtx, cancel := context.WithTimeout(ctx, time.Minute)
		updateErr := m.updateSavedProfile(itemCtx, item, index == 0)
		cancel()
		if ctx.Err() != nil {
			break
		}
		if updateErr != nil {
			failures[id] = updateErr
		} else {
			updated++
		}
	}
	return updated, failures, ctx.Err()
}
