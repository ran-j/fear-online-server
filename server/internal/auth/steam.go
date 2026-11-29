package auth

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"go-service-template/pkg/logger"
)

// Steam checks a launcher's Steam session ticket with Steam's Web API
// (ISteamUserAuth/AuthenticateUserTicket) and accepts the login only when
// Steam says the ticket belongs to the claimed Steam ID.
type Steam struct {
	logger logger.Interface
	key    string
	appID  string
	client *http.Client
	api    string
	pause  time.Duration
}

const steamAuthURL = "https://api.steampowered.com/ISteamUserAuth/AuthenticateUserTicket/v1/"

// FearOnlineAppID is F.E.A.R. Online's Steam app id.
const FearOnlineAppID = "223650"

func NewSteam(logger logger.Interface, key, appID string) *Steam {
	return &Steam{logger: logger, key: key, appID: appID, client: &http.Client{Timeout: steamAuthTimeout}, api: steamAuthURL, pause: steamAuthPause}
}

type steamAuthResponse struct {
	Response struct {
		Params *struct {
			Result          string `json:"result"`
			SteamID         string `json:"steamid"`
			OwnerSteamID    string `json:"ownersteamid"`
			VACBanned       bool   `json:"vacbanned"`
			PublisherBanned bool   `json:"publisherbanned"`
		} `json:"params"`
		Error *struct {
			Code int    `json:"errorcode"`
			Desc string `json:"errordesc"`
		} `json:"error"`
	} `json:"response"`
}

func (s *Steam) Authenticate(steamID, sessionTicket string) (Result, error) {
	if steamID == "" || sessionTicket == "" {
		return Result{OK: false}, nil
	}
	if _, err := hex.DecodeString(sessionTicket); err != nil {
		return Result{OK: false}, nil
	}
	query := url.Values{"key": {s.key}, "appid": {s.appID}, "ticket": {sessionTicket}}
	var body steamAuthResponse
	var err error
	// Steam's Web API sometimes hangs or answers 5xx for a moment (two
	// launcher logins failed that way on 2026-11-27, 8 s timeouts, and the
	// same player got in minutes later). Ask again before failing the login.
	for attempt := 1; attempt <= steamAuthAttempts; attempt++ {
		var retry bool
		body, retry, err = s.ask(query)
		if err == nil || !retry {
			break
		}
		if attempt < steamAuthAttempts {
			s.logger.Warn(fmt.Sprintf("steam auth: attempt %d for steam_id=%s: %v; asking again", attempt, steamID, err))
			time.Sleep(s.pause)
		}
	}
	if err != nil {
		return Result{}, err
	}
	if e := body.Response.Error; e != nil {
		s.logger.Warn(fmt.Sprintf("steam auth: ticket for steam_id=%s refused: %d %s", steamID, e.Code, e.Desc))
		return Result{OK: false}, nil
	}
	p := body.Response.Params
	if p == nil || p.Result != "OK" {
		return Result{OK: false}, nil
	}
	if p.SteamID != steamID {
		s.logger.Warn(fmt.Sprintf("steam auth: ticket is for %s, launcher claimed %s", p.SteamID, steamID))
		return Result{OK: false}, nil
	}
	return Result{OK: true, SteamID: p.SteamID}, nil
}

// steamAuthAttempts tries of steamAuthTimeout each, steamAuthPause apart:
// at most about 16 s before the launcher gets its answer.
const (
	steamAuthAttempts = 3
	steamAuthTimeout  = 5 * time.Second
	steamAuthPause    = 500 * time.Millisecond
)

// ask makes one AuthenticateUserTicket call. retry is true when the failure
// is Steam's (no answer, 5xx, 429), not the ticket's or the key's.
func (s *Steam) ask(query url.Values) (steamAuthResponse, bool, error) {
	var body steamAuthResponse
	req, err := http.NewRequest(http.MethodGet, s.api+"?"+query.Encode(), nil)
	if err != nil {
		return body, false, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// Never print err itself: it carries the request URL, and with it the
		// key. The inner error (timeout, DNS, refused) does not.
		reason := "no answer"
		var uerr *url.Error
		if errors.As(err, &uerr) {
			if uerr.Timeout() {
				reason = "timed out"
			} else if uerr.Err != nil {
				reason = uerr.Err.Error()
			}
		}
		return body, true, fmt.Errorf("steam auth request failed (%s)", reason)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return body, false, fmt.Errorf("steam refused the Web API key (HTTP %d): AuthenticateUserTicket may need the game publisher's key", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return body, retry, fmt.Errorf("steam auth answered HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return body, true, fmt.Errorf("steam auth answer unreadable: %w", err)
	}
	return body, false, nil
}
