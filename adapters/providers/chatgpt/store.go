package chatgpt

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/filelock"
)

const (
	hostIDName     = "host-id"
	lockName       = "lock"
	maxRecordBytes = 64 << 10
	// lockWait covers one refresh request by another process.
	lockWait = 2 * requestTimeout
)

var (
	hostIDPattern     = regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	recordNamePattern = regexp.MustCompile(`^account-[0-9a-f]{32}\.json$`)
)

// record is one registration's credential file. Sign-out clears the token
// fields and keeps the rest, so that a later sign-in reuses the client ID.
type record struct {
	Issuer            string    `json:"issuer"`
	Subject           string    `json:"subject"`
	ClientID          string    `json:"client_id"`
	Email             string    `json:"email,omitempty"`
	IDToken           string    `json:"id_token,omitempty"`
	AccessToken       string    `json:"access_token,omitempty"`
	RefreshToken      string    `json:"refresh_token,omitempty"`
	ExpiresAt         time.Time `json:"expires_at,omitzero"`
	EarliestRefreshAt time.Time `json:"earliest_refresh_at,omitzero"`
	Scopes            []string  `json:"scopes,omitempty"`
	SavedAt           time.Time `json:"saved_at"`
}

func (r record) account() Account {
	return Account{ClientID: r.ClientID, Subject: r.Subject, Email: r.Email, SignedIn: r.AccessToken != "", PlanUsage: r.AccessToken != "" && hasScope(r.Scopes, planScope)}
}

// clearTokens removes the tokens and keeps the account-to-client mapping.
func (r *record) clearTokens() {
	r.IDToken, r.AccessToken, r.RefreshToken = "", "", ""
	r.ExpiresAt, r.EarliestRefreshAt, r.Scopes = time.Time{}, time.Time{}, nil
}

func recordName(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return "account-" + hex.EncodeToString(sum[:16]) + ".json"
}

// Accounts lists the saved registrations, sorted by email and client ID.
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	pin, exists, err := c.prepare(false)
	if err != nil || !exists {
		return nil, err
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, ErrUnavailable
	}
	accounts := []Account{}
	for _, entry := range entries {
		if !recordNamePattern.MatchString(entry.Name()) {
			continue
		}
		saved, found, err := c.readRecord(pin, entry.Name(), "")
		if err != nil {
			return nil, err
		}
		if found {
			accounts = append(accounts, saved.account())
		}
	}
	slices.SortFunc(accounts, func(a, b Account) int {
		return cmp.Or(cmp.Compare(a.Email, b.Email), cmp.Compare(a.ClientID, b.ClientID))
	})
	return accounts, nil
}

// loadRecord returns the record for clientID, or ErrNoAccount.
func (c *Client) loadRecord(pin *fileauthority.DirectoryPin, clientID string) (record, error) {
	if !clientIDPattern.MatchString(clientID) {
		return record{}, ErrNoAccount
	}
	saved, found, err := c.readRecord(pin, recordName(clientID), clientID)
	if err != nil {
		return record{}, err
	}
	if !found {
		return record{}, ErrNoAccount
	}
	return saved, nil
}

// readRecord reads and checks the record file name. With clientID set, the
// record must belong to it.
func (c *Client) readRecord(pin *fileauthority.DirectoryPin, name, clientID string) (record, bool, error) {
	data, found, err := c.read(pin, name, maxRecordBytes)
	if err != nil || !found {
		return record{}, found, err
	}
	var saved record
	if json.Unmarshal(data, &saved) != nil || saved.Issuer != c.issuer || saved.Subject == "" || !clientIDPattern.MatchString(saved.ClientID) || recordName(saved.ClientID) != name || clientID != "" && saved.ClientID != clientID || saved.AccessToken != "" && saved.ExpiresAt.IsZero() {
		return record{}, false, fmt.Errorf("%w: %s is not a ChatGPT credential record", ErrUnavailable, name)
	}
	return saved, true, nil
}

func (c *Client) saveRecord(ctx context.Context, pin *fileauthority.DirectoryPin, saved record) error {
	saved.SavedAt = c.now().UTC()
	data, err := json.Marshal(saved)
	if err != nil {
		return ErrUnavailable
	}
	return c.replace(ctx, pin, recordName(saved.ClientID), data, maxRecordBytes)
}

// hostID returns this host's ext_agent_host_id, creating and saving a
// UUIDv4 one on first use. It is kept apart from every credential record.
func (c *Client) hostID(ctx context.Context) (string, error) {
	pin, _, err := c.prepare(true)
	if err != nil {
		return "", err
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	data, found, err := c.read(pin, hostIDName, 128)
	if err != nil {
		return "", err
	}
	if found {
		if !hostIDPattern.Match(data) {
			return "", fmt.Errorf("%w: %s is not a host ID", ErrUnavailable, hostIDName)
		}
		return string(data), nil
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", ErrUnavailable
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	text := hex.EncodeToString(id)
	host := "urn:uuid:" + text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
	if err := c.replace(ctx, pin, hostIDName, []byte(host), 128); err != nil {
		return "", err
	}
	return host, nil
}

// prepare checks the folder and, with create, makes it. It reports false when
// the folder does not exist and create is not set.
func (c *Client) prepare(create bool) (*fileauthority.DirectoryPin, bool, error) {
	if create {
		if err := fileauthority.MkdirAllPrivate(c.dir); err != nil {
			return nil, false, fmt.Errorf("%w: cannot create %s", ErrUnavailable, c.dir)
		}
	}
	info, err := os.Lstat(c.dir)
	if errors.Is(err, os.ErrNotExist) && !create {
		return nil, false, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, false, fmt.Errorf("%w: %s is not a folder", ErrUnavailable, c.dir)
	}
	if !fileauthority.PrivateDirectory(c.dir, info) {
		return nil, false, fmt.Errorf("%w: %s must be private (%s)", ErrUnavailable, c.dir, fileauthority.PrivateDirectoryRequirement(info))
	}
	pin, err := fileauthority.PinDirectory(c.dir)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %s or a parent folder is not owned by this account or is writable by others", ErrUnavailable, c.dir)
	}
	return pin, true, nil
}

// lock takes the folder's lock, waiting up to lockWait. It serializes
// refreshes and record writes across processes. Reads take it too, because
// on Windows a rename fails while another process has the target open.
func (c *Client) lock(ctx context.Context, pin *fileauthority.DirectoryPin) (*filelock.Lock, error) {
	deadline := time.Now().Add(lockWait)
	for {
		if pin.Recheck() != nil {
			return nil, ErrUnavailable
		}
		lock, err := filelock.Acquire(filepath.Join(c.dir, lockName))
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, filelock.ErrLocked) || time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: cannot lock %s", ErrUnavailable, c.dir)
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// read returns a protected file's bytes, or found false when it does not
// exist. The file must be private to this account under the pinned folder
// and must not change while it is read.
func (c *Client) read(pin *fileauthority.DirectoryPin, name string, limit int) ([]byte, bool, error) {
	path := filepath.Join(c.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !fileauthority.PrivateFile(path, info) {
		return nil, false, fmt.Errorf("%w: %s must be %s", ErrUnavailable, name, fileauthority.PrivateFileRequirement())
	}
	file, err := fileauthority.OpenReadOnly(path)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %s is not a protected file", ErrUnavailable, name)
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !fileauthority.PrivateOpenFile(file, before) || before.Size() > int64(limit) {
		return nil, false, fmt.Errorf("%w: %s is not a protected file within its size bound", ErrUnavailable, name)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	after, statErr := file.Stat()
	if err != nil || statErr != nil || len(data) > limit || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || pin.Recheck() != nil {
		return nil, false, fmt.Errorf("%w: %s changed or could not be read", ErrUnavailable, name)
	}
	return data, true, nil
}

// replace installs content as name through a new protected temporary file
// and a rename, then syncs the folder.
func (c *Client) replace(ctx context.Context, pin *fileauthority.DirectoryPin, name string, content []byte, limit int) error {
	target := filepath.Join(c.dir, name)
	if info, err := os.Lstat(target); err == nil && (info.Mode()&os.ModeSymlink != 0 || !fileauthority.PrivateFile(target, info)) {
		return fmt.Errorf("%w: %s must be %s", ErrUnavailable, name, fileauthority.PrivateFileRequirement())
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return ErrUnavailable
	}
	temporary := filepath.Join(c.dir, "."+name+"."+hex.EncodeToString(suffix)+".tmp")
	defer func() { _ = os.Remove(temporary) }()
	if err := fileauthority.WriteNewProtectedFile(ctx, temporary, content, limit); err != nil {
		return fmt.Errorf("%w: cannot write in %s", ErrUnavailable, c.dir)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if pin.Recheck() != nil {
		return fmt.Errorf("%w: %s changed while %s was replaced", ErrUnavailable, c.dir, name)
	}
	if err := os.Rename(temporary, target); err != nil {
		return fmt.Errorf("%w: cannot replace %s", ErrUnavailable, name)
	}
	if err := fileauthority.SyncDirectory(c.dir); err != nil {
		return fmt.Errorf("%w: cannot sync %s", ErrUnavailable, c.dir)
	}
	return nil
}
