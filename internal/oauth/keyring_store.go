package oauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	// keyringService is the service name used in the system keychain.
	keyringService = "mcpmu"

	// keyringIndexKey is the key used to store the list of server URLs.
	keyringIndexKey = "_index"

	// keyringChunkSize keeps each item under macOS's limit: go-keyring
	// base64-encodes the value into a `security -i` command capped at 4096 bytes.
	keyringChunkSize = 2000

	// keyringChunkedPrefix marks a value split across items as
	// "<prefix><generation>:<count>"; chunks live at "<key>#<generation>.<i>".
	keyringChunkedPrefix = "mcpmu-chunked:"
)

// KeyringStore stores credentials in the system keychain.
type KeyringStore struct {
	mu sync.RWMutex
}

// NewKeyringStore creates a new keyring-based credential store.
// Returns an error if the keyring is not available.
func NewKeyringStore() (*KeyringStore, error) {
	// Test keyring availability by trying to read a non-existent key
	_, err := keyring.Get(keyringService, "_test_availability")
	if err != nil && err != keyring.ErrNotFound {
		return nil, fmt.Errorf("keyring not available: %w", err)
	}

	return &KeyringStore{}, nil
}

// Get retrieves credentials for a server by URL.
func (s *KeyringStore) Get(serverURL string) (*Credential, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key := urlToKey(serverURL)
	data, err := readKeyringValue(key)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("keyring get: %w", err)
	}

	var cred Credential
	if err := json.Unmarshal([]byte(data), &cred); err != nil {
		return nil, fmt.Errorf("parse credential: %w", err)
	}

	return &cred, nil
}

// Put stores credentials for a server.
func (s *KeyringStore) Put(cred *Credential) error {
	if err := cred.Validate(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("marshal credential: %w", err)
	}

	key := urlToKey(cred.ServerURL)
	if err := writeKeyringValue(key, string(data)); err != nil {
		return fmt.Errorf("keyring set: %w", err)
	}

	// Update index
	return s.addToIndex(cred.ServerURL)
}

// Delete removes credentials for a server.
func (s *KeyringStore) Delete(serverURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := urlToKey(serverURL)
	if err := deleteKeyringValue(key); err != nil {
		if !errors.Is(err, keyring.ErrNotFound) {
			return fmt.Errorf("keyring delete: %w", err)
		}
	}

	// Update index
	return s.removeFromIndex(serverURL)
}

// List returns all stored credentials.
func (s *KeyringStore) List() ([]*Credential, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	urls, err := s.loadIndex()
	if err != nil {
		return nil, err
	}

	creds := make([]*Credential, 0, len(urls))
	for _, url := range urls {
		key := urlToKey(url)
		data, err := readKeyringValue(key)
		if err != nil {
			if errors.Is(err, keyring.ErrNotFound) {
				continue // Skip missing entries
			}
			return nil, fmt.Errorf("keyring get %s: %w", url, err)
		}

		var cred Credential
		if err := json.Unmarshal([]byte(data), &cred); err != nil {
			continue // Skip corrupted entries
		}

		creds = append(creds, &cred)
	}

	return creds, nil
}

// loadIndex reads the list of stored server URLs (caller must hold lock).
func (s *KeyringStore) loadIndex() ([]string, error) {
	data, err := readKeyringValue(keyringIndexKey)
	if err != nil {
		// Only a missing index is empty. A wrapped ErrNotFound means a
		// referenced chunk is missing; never overwrite that index.
		if err == keyring.ErrNotFound {
			return []string{}, nil
		}
		return nil, fmt.Errorf("keyring get index: %w", err)
	}

	if data == "" {
		return []string{}, nil
	}

	var urls []string
	if err := json.Unmarshal([]byte(data), &urls); err != nil {
		return nil, fmt.Errorf("parse index: %w", err)
	}

	return urls, nil
}

// saveIndex writes the list of stored server URLs (caller must hold lock).
func (s *KeyringStore) saveIndex(urls []string) error {
	data, err := json.Marshal(urls)
	if err != nil {
		return fmt.Errorf("marshal index: %w", err)
	}

	if err := writeKeyringValue(keyringIndexKey, string(data)); err != nil {
		return fmt.Errorf("keyring set index: %w", err)
	}

	return nil
}

// addToIndex adds a URL to the index (caller must hold lock).
func (s *KeyringStore) addToIndex(url string) error {
	urls, err := s.loadIndex()
	if err != nil {
		return err
	}

	// Check if already exists
	if slices.Contains(urls, url) {
		return nil
	}

	urls = append(urls, url)
	return s.saveIndex(urls)
}

// removeFromIndex removes a URL from the index (caller must hold lock).
func (s *KeyringStore) removeFromIndex(url string) error {
	urls, err := s.loadIndex()
	if err != nil {
		return err
	}

	filtered := make([]string, 0, len(urls))
	for _, u := range urls {
		if u != url {
			filtered = append(filtered, u)
		}
	}

	return s.saveIndex(filtered)
}

// readKeyringValue reads a value written by writeKeyringValue, joining chunks.
func readKeyringValue(key string) (string, error) {
	data, err := keyring.Get(keyringService, key)
	if err != nil {
		return "", err
	}
	gen, count, chunked := parseChunkMarker(data)
	if !chunked {
		return data, nil
	}
	var b strings.Builder
	for i := range count {
		part, err := keyring.Get(keyringService, chunkKey(key, gen, i))
		if err != nil {
			return "", fmt.Errorf("chunk %d of %d: %w", i+1, count, err)
		}
		b.WriteString(part)
	}
	return b.String(), nil
}

// writeKeyringValue stores data at key, splitting it into chunks when too big
// for one item. New chunks are written before the marker that points at them.
func writeKeyringValue(key, data string) error {
	old, _ := keyring.Get(keyringService, key)
	if len(data) <= keyringChunkSize {
		if err := keyring.Set(keyringService, key, data); err != nil {
			return err
		}
		deleteChunks(key, old)
		return nil
	}

	gen := strconv.FormatInt(time.Now().UnixNano(), 36)
	count := (len(data) + keyringChunkSize - 1) / keyringChunkSize
	for i := range count {
		part := data[i*keyringChunkSize : min((i+1)*keyringChunkSize, len(data))]
		if err := keyring.Set(keyringService, chunkKey(key, gen, i), part); err != nil {
			deleteChunks(key, keyringChunkedPrefix+gen+":"+strconv.Itoa(i))
			return err
		}
	}
	if err := keyring.Set(keyringService, key, keyringChunkedPrefix+gen+":"+strconv.Itoa(count)); err != nil {
		deleteChunks(key, keyringChunkedPrefix+gen+":"+strconv.Itoa(count))
		return err
	}
	deleteChunks(key, old)
	return nil
}

// deleteKeyringValue removes key and any chunks it points at.
func deleteKeyringValue(key string) error {
	old, err := keyring.Get(keyringService, key)
	if err != nil {
		return err
	}
	deleteChunks(key, old)
	return keyring.Delete(keyringService, key)
}

// deleteChunks best-effort removes the chunks a marker value points at.
func deleteChunks(key, marker string) {
	gen, count, chunked := parseChunkMarker(marker)
	if !chunked {
		return
	}
	for i := range count {
		_ = keyring.Delete(keyringService, chunkKey(key, gen, i))
	}
}

func parseChunkMarker(value string) (gen string, count int, ok bool) {
	rest, found := strings.CutPrefix(value, keyringChunkedPrefix)
	if !found {
		return "", 0, false
	}
	gen, countStr, found := strings.Cut(rest, ":")
	if !found || gen == "" {
		return "", 0, false
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count < 1 {
		return "", 0, false
	}
	return gen, count, true
}

func chunkKey(key, gen string, i int) string {
	return key + "#" + gen + "." + strconv.Itoa(i)
}

var urlKeyReplacer = strings.NewReplacer("://", "_", "/", "_", ":", "_")

// urlToKey converts a server URL to a keyring key.
// URLs are sanitized to be valid keyring keys.
func urlToKey(url string) string {
	return urlKeyReplacer.Replace(url)
}
