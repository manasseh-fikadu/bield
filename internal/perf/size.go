package main

import (
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

type counter int64

func (c *counter) Write(p []byte) (int, error) {
	*c += counter(len(p))
	return len(p), nil
}

func measureSize(_ context.Context, b *bench) error {
	f, err := os.Open(b.bin)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var packed counter
	// A release is a .tar.gz of the binary and a few small text files.
	zw, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	raw, err := io.Copy(zw, f)
	if err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	web, err := dirSize("web/build")
	if err != nil {
		return err
	}
	b.set("size.binary", float64(raw)/1e6)
	b.set("size.download", float64(packed)/1e6)
	b.set("size.web", web/1e6)
	return nil
}

// dirSize returns how many bytes the files in a directory take.
func dirSize(dir string) (float64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		n += info.Size()
		return nil
	})
	return float64(n), err
}
