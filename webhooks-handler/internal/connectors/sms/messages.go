package sms

import "strings"

type SmsMessage struct {
	Body string
}

// smsMessages is keyed by language, then Message Type. The Message Types are
// known Trigger values: keep docs/openapi.yaml in step.
var smsMessages = map[string]map[string]SmsMessage{
	"bg": {
		"SignIn":         {Body: "Кодът Ви за вход е {{code}}"},
		"Register":       {Body: "Кодът Ви за регистрация е {{code}}"},
		"ForgotPassword": {Body: "Кодът Ви за нулиране на парола е {{code}}"},
		"Continue":       {Body: "Кодът Ви за потвърждение е {{code}}"},
		"Generic":        {Body: "Кодът Ви за потвърждение е {{code}}"},
	},
	"en": {
		"SignIn":         {Body: "Your sign-in code is {{code}}"},
		"Register":       {Body: "Your registration code is {{code}}"},
		"ForgotPassword": {Body: "Your password reset code is {{code}}"},
		"Continue":       {Body: "Your verification code is {{code}}"},
		"Generic":        {Body: "Your verification code is {{code}}"},
	},
}

func GetMessage(lang, msgType string) SmsMessage {
	msgs, ok := smsMessages[lang]
	if !ok {
		msgs = smsMessages["en"]
	}
	m, ok := msgs[msgType]
	if !ok {
		m = msgs["Generic"]
	}
	return m
}

var smsPrefixes = map[string]string{
	"bg": "SELIA: ",
	"en": "SELIA: ",
}

var smsSenders = map[string]string{
	"bg": "SELIA",
	"en": "SELIA",
}

func senderForLang(lang string) string {
	s, ok := smsSenders[lang]
	if !ok {
		return smsSenders["en"]
	}
	return s
}

func Render(lang, msgType, code string) string {
	m := GetMessage(lang, msgType)
	prefix := smsPrefixes[lang]
	if prefix == "" {
		prefix = smsPrefixes["en"]
	}
	return prefix + strings.ReplaceAll(m.Body, "{{code}}", code)
}
