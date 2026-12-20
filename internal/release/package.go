package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	licenseName = "LICENSE"
	noticesName = "THIRD-PARTY-NOTICES.txt"
)

type packageEntry struct {
	name string
	mode fs.FileMode
	data []byte
}

func packageBinaries(dist string, binaries []string) error {
	output := filepath.Join(dist, "packages")
	// #nosec G301 -- This directory holds public distribution packages.
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	// #nosec G304 -- The release builder supplies the distribution directory and a fixed license filename.
	license, err := os.ReadFile(filepath.Join(dist, licenseName))
	if err != nil {
		return err
	}
	// #nosec G304 -- The release builder supplies the distribution directory and a fixed notice filename.
	notices, err := os.ReadFile(filepath.Join(dist, noticesName))
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, binary := range binaries {
		// #nosec G304 -- The release builder generates binary names from the supported OS and CPU list.
		data, err := os.ReadFile(filepath.Join(dist, binary))
		if err != nil {
			return err
		}
		target, windows := strings.CutSuffix(binary, ".exe")
		name, executable := target+".tar.gz", "rokadoc-cli"
		pack := writeTarGz
		if windows {
			name, executable = target+".zip", "rokadoc-cli.exe"
			pack = writeZip
		}
		path := filepath.Join(output, name)
		entries := []packageEntry{
			{executable, 0o755, data},
			{licenseName, 0o644, license},
			{noticesName, 0o644, notices},
		}
		if err := writePackage(path, entries, pack); err != nil {
			return fmt.Errorf("package %s: %w", binary, err)
		}
		digest, err := checksum(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", digest, name)
	}
	// #nosec G306 -- The archive checksums are public release metadata.
	return os.WriteFile(filepath.Join(output, "SHA256SUMS"), []byte(sums.String()), 0o644)
}

func writePackage(path string, entries []packageEntry, pack func(io.Writer, []packageEntry) error) (err error) {
	// #nosec G304 -- packageBinaries constructs the path from the generated binary name.
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return pack(file, entries)
}

func writeZip(out io.Writer, entries []packageEntry) (err error) {
	archive := zip.NewWriter(out)
	defer func() { err = errors.Join(err, archive.Close()) }()
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
		header.SetMode(entry.mode)
		file, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := file.Write(entry.data); err != nil {
			return err
		}
	}
	return nil
}

func writeTarGz(out io.Writer, entries []packageEntry) (err error) {
	compressed := gzip.NewWriter(out)
	defer func() { err = errors.Join(err, compressed.Close()) }()
	archive := tar.NewWriter(compressed)
	defer func() { err = errors.Join(err, archive.Close()) }()
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: int64(entry.mode), Size: int64(len(entry.data))}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err := archive.Write(entry.data); err != nil {
			return err
		}
	}
	return nil
}
