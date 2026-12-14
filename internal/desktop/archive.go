package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"manifold/internal/secrets"

	"github.com/google/uuid"
)

// Each line uses the same authenticated envelope as the credential store.
// The sealed header fixes the exact length and a fresh identity. Binding
// each block to its file and offset prevents substitution and reordering.
const archiveHeader = "manifold/database-backup/v1"
const blockSize = 256 << 10

type backupHeader struct {
	ID      uuid.UUID `json:"id"`
	Bytes   int64     `json:"bytes"`
	Created time.Time `json:"created"`
}

func (h backupHeader) aad(offset int64) string {
	return fmt.Sprintf("%s/%s/%d", archiveHeader, h.ID, offset)
}

var errArchive = errors.New("cannot verify this backup with the original profile key")

func sealArchive(ctx context.Context, key secrets.Codec, w io.Writer, r io.Reader, size int64, created time.Time) error {
	hdr := backupHeader{ID: uuid.New(), Bytes: size, Created: created}
	raw, err := json.Marshal(hdr)
	if err != nil || size <= 0 {
		return errArchive
	}
	write := func(plain, aad string) error {
		sealed, e := key.SealString(plain, aad)
		if e != nil {
			return e
		}
		_, e = io.WriteString(w, sealed+"\n")
		return e
	}
	if err := write(string(raw), archiveHeader); err != nil {
		return err
	}
	buf := make([]byte, blockSize)
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := buf[:min(size-offset, blockSize)]
		if _, err := io.ReadFull(r, block); err != nil {
			return err
		}
		// Force an envelope even if a page begins with the codec's sentinel.
		if err := write(":"+string(block), hdr.aad(offset)); err != nil {
			return err
		}
		offset += int64(len(block))
	}
	return nil
}

func openArchive(ctx context.Context, key secrets.Codec, w io.Writer, r io.Reader) (time.Time, error) {
	var zero time.Time
	reader := bufio.NewReaderSize(r, 2*blockSize)
	read := func(aad string) (string, error) {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return "", errArchive
		}
		sealed := string(line[:len(line)-1])
		if !key.IsSealed(sealed) {
			return "", errArchive
		}
		return key.OpenString(sealed, aad)
	}
	raw, err := read(archiveHeader)
	var hdr backupHeader
	if err != nil || len(raw) > 1024 || json.Unmarshal([]byte(raw), &hdr) != nil || hdr.Bytes <= 0 || hdr.ID == uuid.Nil || hdr.Created.IsZero() {
		return zero, errArchive
	}
	for offset := int64(0); offset < hdr.Bytes; {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		block, err := read(hdr.aad(offset))
		if err != nil || int64(len(block)) != 1+min(blockSize, hdr.Bytes-offset) || block[0] != ':' {
			return zero, errArchive
		}
		if _, err = io.WriteString(w, block[1:]); err != nil {
			return zero, err
		}
		offset += int64(len(block) - 1)
	}
	if _, err = reader.ReadByte(); err != io.EOF {
		return zero, errArchive
	}
	return hdr.Created, nil
}
