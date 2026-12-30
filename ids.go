package sahara

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
)

// Contract, shapes: how many bytes the other clients make an ID from, so that a key gives the same ID.
const uniqueBytes = 16

var idEncoding = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)

// NewSandboxID makes an ID that no other sandbox has.
func NewSandboxID() string {
	return "sb_" + newUnique()
}

// NewSnapshotID makes an ID that no other snapshot has.
func NewSnapshotID() string {
	return "sn_" + newUnique()
}

func newUnique() string {
	random := make([]byte, uniqueBytes)
	rand.Read(random)
	return idEncoding.EncodeToString(random)
}

// SandboxID makes an ID from a key of the caller's. The same key gives the same ID.
func SandboxID(key string) string {
	return "sb_" + uniqueOf(key)
}

// SnapshotID makes an ID from a key of the caller's. The same key gives the same ID.
func SnapshotID(key string) string {
	return "sn_" + uniqueOf(key)
}

func uniqueOf(key string) string {
	digest := sha256.Sum256([]byte(key))
	return idEncoding.EncodeToString(digest[:uniqueBytes])
}
