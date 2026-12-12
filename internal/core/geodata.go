package core

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Nyakooo/termihomo/internal/i18n"
)

// The release executable carries the same four database formats as FlClash.
// Extraction is local and never blocks profile import on a GitHub download.
//
//go:embed geodata/*
var bundledGeodata embed.FS

type geodataFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func geodataFiles() ([]geodataFile, error) {
	body, err := bundledGeodata.ReadFile("geodata/manifest.json")
	if err != nil {
		return nil, err
	}
	var files []geodataFile
	err = json.Unmarshal(body, &files)
	return files, err
}

func (m Manager) geodataManifestPath() string {
	return filepath.Join(m.Paths.Data, "geodata.json")
}

type cachedDatabase struct {
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Digest   string `json:"sha256"`
}

func (entry cachedDatabase) matches(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && entry.Size > 0 && entry.Size == info.Size() && entry.Modified == info.ModTime().UnixNano() && entry.Digest != ""
}

func (m Manager) readGeodataManifest() map[string]cachedDatabase {
	var manifest map[string]cachedDatabase
	body, err := os.ReadFile(m.geodataManifestPath())
	if err != nil || json.Unmarshal(body, &manifest) != nil || manifest == nil {
		return make(map[string]cachedDatabase)
	}
	return manifest
}

// Keep complete cached databases, including previously downloaded versions.
// Missing or known partial files are repaired from the embedded snapshot.
func (m Manager) ensureGeodata(ctx context.Context) error {
	return m.checkGeodata(ctx, false)
}

func (m Manager) checkGeodata(ctx context.Context, verify bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(m.runDir(), 0700); err != nil {
		return err
	}
	files, err := geodataFiles()
	if err != nil {
		return err
	}
	ready := func(manifest map[string]cachedDatabase, file geodataFile) bool {
		info, _ := os.Stat(filepath.Join(m.runDir(), file.Name))
		return manifest[file.Name].matches(info)
	}
	if !verify {
		manifest := m.readGeodataManifest()
		complete := true
		for _, file := range files {
			complete = complete && ready(manifest, file)
		}
		if complete {
			return nil
		}
	}
	lock, err := m.Paths.LockGeodata()
	if err != nil {
		return err
	}
	defer lock.Close()
	manifest := m.readGeodataManifest()
	reportProfileProgress(ctx, "Preparing local databases")
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(m.runDir(), file.Name)
		info, err := os.Stat(target)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		cached := manifest[file.Name]
		known := cached.matches(info)
		if known && !verify {
			continue
		}
		digest := ""
		if info != nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= 64<<20 {
			body, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(body)
			digest = hex.EncodeToString(sum[:])
			if known && digest == cached.Digest {
				continue
			}
			if known || !validGeodata(body, file.Name) {
				digest = ""
			}
		}
		if digest == "" {
			if err := m.extractGeodata(ctx, file); err != nil {
				return err
			}
			digest = file.SHA256
			info, err = os.Stat(target)
			if err != nil {
				return err
			}
		}
		manifest[file.Name] = cachedDatabase{info.Size(), info.ModTime().UnixNano(), digest}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Persist each completed file so cancellation does not repeat its extraction.
		body, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		if err := atomicWrite(m.geodataManifestPath(), body); err != nil {
			return err
		}
	}
	return nil
}

func (m Manager) extractGeodata(ctx context.Context, file geodataFile) error {
	compressed, err := bundledGeodata.Open("geodata/" + file.Name + ".gz")
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, file.Size+1))
	if err != nil {
		return err
	}
	digest := sha256.Sum256(body)
	if int64(len(body)) != file.Size || hex.EncodeToString(digest[:]) != file.SHA256 {
		return fmt.Errorf("%s: %w", file.Name, i18n.Message("Bundled database verification failed"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return atomicWrite(filepath.Join(m.runDir(), file.Name), body)
}
