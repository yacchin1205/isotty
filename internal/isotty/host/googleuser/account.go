// Package googleuser keeps the human's own Google accounts on the host: the
// OAuth client they made for themselves in Google Auth Platform's Personal
// mode, and the refresh token their consent gave it. The token reaches all
// the human can open, so it never leaves the host; a relay that serves the
// VM from one Google service, such as Gmail, asks for the scopes it needs
// and narrows what the VM gets. See docs/GOOGLE_USER.md.
package googleuser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Name is the directory of the accounts under the isotty home and the host
// subcommand.
const Name = "google-user"

// Account is one Google account the human consented with on this host.
// Scopes are those Google says the consent covers so far.
type Account struct {
	Address      string   `json:"address"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	AuthURI      string   `json:"auth_uri"`
	TokenURI     string   `json:"token_uri"`
	RefreshToken string   `json:"refresh_token"`
	Scopes       []string `json:"scopes"`
}

// Has reports whether the consent covers every scope.
func (a Account) Has(scopes []string) bool {
	for _, scope := range scopes {
		if !slices.Contains(a.Scopes, scope) {
			return false
		}
	}
	return true
}

var addressPattern = regexp.MustCompile(`^[^@/\\\s]+@[^@/\\\s]+$`)

func ValidateAddress(address string) error {
	if !addressPattern.MatchString(address) || strings.HasPrefix(address, ".") {
		return fmt.Errorf("invalid account %q: expected the address `isotty host google-user login` printed", address)
	}
	return nil
}

func AccountDir(homeDir string) string {
	return filepath.Join(homeDir, Name)
}

func AccountPath(homeDir, address string) string {
	return filepath.Join(AccountDir(homeDir), address+".json")
}

func LoadAccount(homeDir, address string) (Account, error) {
	if err := ValidateAddress(address); err != nil {
		return Account{}, err
	}
	path := AccountPath(homeDir, address)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Account{}, fmt.Errorf("%s does not exist; run `isotty host google-user login <client JSON>` and consent as %s first", path, address)
		}
		return Account{}, fmt.Errorf("read %s: %w", path, err)
	}
	var account Account
	if err := json.Unmarshal(data, &account); err != nil {
		return Account{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for key, value := range map[string]string{"address": account.Address, "client_id": account.ClientID, "auth_uri": account.AuthURI, "token_uri": account.TokenURI, "refresh_token": account.RefreshToken} {
		if strings.TrimSpace(value) == "" {
			return Account{}, fmt.Errorf("%s does not define %s", path, key)
		}
	}
	if account.Address != address {
		return Account{}, fmt.Errorf("%s holds the account %s", path, account.Address)
	}
	return account, nil
}

// SaveAccount writes the account for the host only to read.
func SaveAccount(homeDir string, account Account) error {
	if err := ValidateAddress(account.Address); err != nil {
		return err
	}
	sort.Strings(account.Scopes)
	data, err := json.MarshalIndent(account, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(AccountDir(homeDir), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", AccountDir(homeDir), err)
	}
	return os.WriteFile(AccountPath(homeDir, account.Address), data, 0o600)
}

// Accounts lists the accounts on this host by address.
func Accounts(homeDir string) ([]Account, error) {
	entries, err := os.ReadDir(AccountDir(homeDir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", AccountDir(homeDir), err)
	}
	var accounts []Account
	for _, entry := range entries {
		address, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() {
			continue
		}
		account, err := LoadAccount(homeDir, address)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, nil
}
