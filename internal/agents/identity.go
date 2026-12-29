package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// Normal login probes keep the original masked hint. Only the dedicated
// account details request may return the validated email after a recheck.
type loginIdentity struct {
	id, hint, email string
}

var (
	errAccount     = errors.New("本机登录与所选账号不一致或无法核实，请在原应用切换账号后重试。未发送问题")
	emailPattern   = regexp.MustCompile(`^([a-zA-Z0-9._+%-]+)@([a-zA-Z0-9.-]+)$`)
	googleLogin    = regexp.MustCompile(`^Signed in as ([^\s@]+@[^\s@]+) \(Google OAuth\)\.?$`)
	cursorLogin    = regexp.MustCompile(`^(?:✓ )?Logged in as ([^\s@]+@[^\s@]+)$`)
	apiLogin       = regexp.MustCompile(`(?i)api[\s_-]*key`)
	numericLoginID = regexp.MustCompile(`^[1-9][0-9]{0,39}$`)
)

func identify(route, user, workspace, email string) loginIdentity {
	address := emailPattern.FindStringSubmatch(email)
	if user != "" {
		if !validID.MatchString(user) {
			return loginIdentity{}
		}
		user = "id:" + user
	} else if address != nil && len(email) <= 254 {
		user = "email:" + strings.ToLower(email)
	} else {
		return loginIdentity{}
	}
	if workspace != "" && !validID.MatchString(workspace) {
		return loginIdentity{}
	}
	digest := sha256.Sum256([]byte("fewpeers/login/v1\x00" + route + "\x00" + user + "\x00" + workspace))
	id := hex.EncodeToString(digest[:16])
	hint := "账号"
	if address != nil && len(email) <= 254 {
		hint = address[1][:1] + "***@" + address[2][:1] + "***"
	} else {
		email = ""
	}
	return loginIdentity{id: id, hint: hint + " · " + id[:6], email: email}
}

func (m *Manager) checkLogin(ctx context.Context, route, folder string) (loginIdentity, error) {
	var args []string
	switch route {
	case "antigravity":
		args = []string{"login", "--status"}
	case "cursor":
		args = []string{"status", "--format", "json"}
	case "grok":
		args = []string{"--no-auto-update", "whoami", "--format", "json"}
	default:
		return loginIdentity{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := m.commandOutput(ctx, route, folder, args...)
	if err != nil || len(out) > 65536 {
		return loginIdentity{}, errAuth
	}
	text := strings.TrimSpace(string(out))
	if route == "grok" {
		var auth struct {
			Status                                           string
			IsAuthenticated, HasAccessToken, HasRefreshToken bool
			AuthType, AuthMethod, LoginMethod                string
			UserInfo                                         json.RawMessage
		}
		if json.Unmarshal(out, &auth) != nil || auth.Status != "authenticated" || !auth.IsAuthenticated || !auth.HasAccessToken || !auth.HasRefreshToken || apiLogin.MatchString(text) {
			return loginIdentity{}, errAuth
		}
		for _, method := range []string{auth.AuthType, auth.AuthMethod, auth.LoginMethod} {
			switch strings.ToLower(method) {
			case "", "oauth", "oauth2", "grok.com", "cached_token":
			default:
				return loginIdentity{}, errAuth
			}
		}
		// Treat profile information separately from the existing OAuth gate.
		// Keep exact IDs even when their integer value exceeds 2^53.
		var info struct {
			UserID json.Number
			Email  string
		}
		if json.Unmarshal(auth.UserInfo, &info) != nil || (info.UserID != "" && !numericLoginID.MatchString(info.UserID.String())) {
			return loginIdentity{}, nil
		}
		return identify(route, info.UserID.String(), "", info.Email), nil
	}
	if route == "cursor" {
		return cursorIdentity(text)
	}
	parts := googleLogin.FindStringSubmatch(text)
	if parts == nil {
		return loginIdentity{}, errAuth
	}
	return identify(route, "", "", parts[1]), nil
}

// Cursor now appends team and session-key lines in text mode. Use its
// structured status, preserving an email-based binding for personal accounts.
func cursorIdentity(text string) (loginIdentity, error) {
	if strings.HasPrefix(text, "{") {
		var auth struct {
			Status                                           string
			IsAuthenticated, HasAccessToken, HasRefreshToken bool
			AuthType, AuthMethod, LoginMethod                string
			UserInfo                                         struct {
				Email  string
				TeamID json.Number
			}
		}
		if json.Unmarshal([]byte(text), &auth) != nil || auth.Status != "authenticated" ||
			!auth.IsAuthenticated || !auth.HasAccessToken || !auth.HasRefreshToken {
			return loginIdentity{}, errAuth
		}
		for _, method := range []string{auth.AuthType, auth.AuthMethod, auth.LoginMethod} {
			switch strings.ToLower(method) {
			case "", "oauth", "oauth2":
			default:
				return loginIdentity{}, errAuth
			}
		}
		team := auth.UserInfo.TeamID.String()
		if team != "" && !numericLoginID.MatchString(team) {
			return loginIdentity{}, errAuth
		}
		return identify("cursor", "", team, auth.UserInfo.Email), nil
	}
	// Some older versions ignore the format option. Require one exact
	// identity and allow only the known session-key line after it.
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	parts := cursorLogin.FindStringSubmatch(lines[0])
	if parts == nil || len(lines) > 2 || (len(lines) == 2 && !strings.HasPrefix(lines[1], "Session key: ")) || apiLogin.MatchString(text) {
		return loginIdentity{}, errAuth
	}
	return identify("cursor", "", "", parts[1]), nil
}

// Login can change between initializing a client and loading its session.
// Confirm the initial identity even for a session without a saved binding.
func (p *peerProcess) confirmIdentity(expected string) error {
	if expected == "" {
		expected = p.login.id
	}
	// A recognized login method alone does not identify who would receive
	// the question. An unbound subscription needs a stable identity too.
	if expected == "" || p.recheck == nil || p.login.id != expected {
		return errAccount
	}
	now, err := p.recheck()
	if err != nil {
		return err
	}
	if now.id != expected {
		return errAccount
	}
	return nil
}
