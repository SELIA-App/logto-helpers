package sms

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	APIURL string
	User   string
	Pass   string
	Lang   string
}

type mobicaRequest struct {
	User string      `json:"user"`
	Pass string      `json:"pass"`
	SMS  []mobicaSMS `json:"sms"`
}

type mobicaSMS struct {
	Phone   int64  `json:"phone"`
	Message string `json:"message"`
	From    string `json:"from,omitempty"`
}

func Send(cfg Config, phone int64, message string) error {
	body := mobicaRequest{
		User: cfg.User,
		Pass: cfg.Pass,
		SMS: []mobicaSMS{{
			Phone:   phone,
			Message: message,
			From:    senderForLang(cfg.Lang),
		}},
	}

	jsonBody, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", cfg.APIURL, bytes.NewReader(jsonBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("mobica API returned %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}

func ParsePhone(s string) (int64, error) {
	var cleaned strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			cleaned.WriteRune(c)
		}
	}
	result := strings.TrimPrefix(cleaned.String(), "00")
	// Strip the national trunk prefix 0 after the Bulgarian country code 359.
	// Users frequently type +359 0888… which otherwise routes the SMS to a
	// non-existent subscriber and the verification code is never delivered.
	if rest, ok := strings.CutPrefix(result, "3590"); ok {
		result = "359" + rest
	}
	if !strings.HasPrefix(result, "359") {
		return 0, fmt.Errorf("unsupported phone number %q: only Bulgarian (+359) numbers are allowed", s)
	}
	if !strings.HasPrefix(result, "3598") {
		return 0, fmt.Errorf("unsupported phone number %q: only Bulgarian mobile (+3598…) numbers are allowed", s)
	}
	if len(result) != 12 {
		return 0, fmt.Errorf("invalid phone number %q: expected 12 digits, got %d", s, len(result))
	}
	return strconv.ParseInt(result, 10, 64)
}
