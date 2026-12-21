package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

type fileIdentity struct {
	Device      string
	Inode       string
	Size        int64
	PrefixHash  string
	PrefixBytes int64
}

func identify(path string) (fileIdentity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileIdentity{}, err
	}
	device, inode := platformIdentity(info)
	if device == "" || inode == "" {
		return fileIdentity{}, fmt.Errorf("cannot determine file identity for %s", path)
	}
	prefixBytes := info.Size()
	if prefixBytes > 4096 {
		prefixBytes = 4096
	}
	prefixHash := ""
	if prefixBytes > 0 {
		file, err := os.Open(path)
		if err != nil {
			return fileIdentity{}, err
		}
		h := sha256.New()
		_, copyErr := io.CopyN(h, file, prefixBytes)
		closeErr := file.Close()
		if copyErr != nil {
			return fileIdentity{}, copyErr
		}
		if closeErr != nil {
			return fileIdentity{}, closeErr
		}
		prefixHash = hex.EncodeToString(h.Sum(nil))
	}
	return fileIdentity{Device: device, Inode: inode, Size: info.Size(), PrefixHash: prefixHash, PrefixBytes: prefixBytes}, nil
}
