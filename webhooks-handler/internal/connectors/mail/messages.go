package mail

import (
	_ "embed"
	"strconv"
	"strings"
	"time"
)

//go:embed layout.html
var layoutHTML string

var logoURL = "https://selia-app.github.io/static-assets/logo.png"

type EmailMessage struct {
	Subject string
	Body    string
}

// emailMessages is keyed by language, then Message Type. The Message Types
// are known Trigger values: keep docs/openapi.yaml in step.
var emailMessages = map[string]map[string]EmailMessage{
	"bg": {
		"SignIn": {
			Subject: "Вашият код за вход",
			Body:    "Вашият код за вход е по-долу.\nВъведете го в отворения прозорец на браузъра, за да влезете.",
		},
		"Register": {
			Subject: "Потвърдете регистрацията си",
			Body:    "Вашият код за регистрация е по-долу.\nВъведете го в отворения прозорец, за да завършите регистрацията си.",
		},
		"ForgotPassword": {
			Subject: "Нулиране на парола",
			Body:    "Вашият код за нулиране на парола е по-долу.\nВъведете го в отворения прозорец, за да зададете нова парола.",
		},
		"Continue": {
			Subject: "Продължете регистрацията",
			Body:    "Вашият код за потвърждение е по-долу.\nВъведете го в отворения прозорец, за да продължите.",
		},
		"Generic": {
			Subject: "Вашият код за потвърждение",
			Body:    "Вашият код за потвърждение е по-долу.\nВъведете го в отворения прозорец.",
		},
	},
	"en": {
		"SignIn": {
			Subject: "Your sign-in code",
			Body:    "Your sign-in code is below.\nEnter it in your open browser window to sign in.",
		},
		"Register": {
			Subject: "Confirm your registration",
			Body:    "Your registration code is below.\nEnter it in your open browser window to finish your registration.",
		},
		"ForgotPassword": {
			Subject: "Reset your password",
			Body:    "Your password reset code is below.\nEnter it in your open browser window to set a new password.",
		},
		"Continue": {
			Subject: "Continue your registration",
			Body:    "Your verification code is below.\nEnter it in your open browser window to continue.",
		},
		"Generic": {
			Subject: "Your verification code",
			Body:    "Your verification code is below.\nEnter it in your open browser window.",
		},
	},
}

var emailFooters = map[string]string{
	"bg": "Кодът е валиден 10 минути.\nАко не сте заявили тази операция, моля игнорирайте това съобщение.",
	"en": "The code is valid for 10 minutes.\nIf you didn't request this, please ignore this email.",
}

var copyrightTexts = map[string]string{
	"bg": "© {{year}} SELIA. Всички права запазени.",
	"en": "© {{year}} SELIA. All rights reserved.",
}

func GetMessage(lang, msgType string) EmailMessage {
	msgs, ok := emailMessages[lang]
	if !ok {
		msgs = emailMessages["en"]
	}
	m, ok := msgs[msgType]
	if !ok {
		m = msgs["Generic"]
	}
	return m
}

func Render(lang, msgType, code string) (subject, plainBody, htmlBody string) {
	m := GetMessage(lang, msgType)
	subject = m.Subject

	note := emailFooters[lang]
	if note == "" {
		note = emailFooters["en"]
	}

	copyright := copyrightTexts[lang]
	if copyright == "" {
		copyright = copyrightTexts["en"]
	}
	copyright = strings.ReplaceAll(copyright, "{{year}}", strconv.Itoa(time.Now().Year()))

	plainBody = m.Body + "\n\n" + code
	if note != "" {
		plainBody += "\n\n" + note
	}
	plainBody += "\n\n" + copyright

	htmlBody = strings.ReplaceAll(layoutHTML, "{{logo}}", logoURL)
	htmlBody = strings.ReplaceAll(htmlBody, "{{lang}}", lang)
	htmlBody = strings.ReplaceAll(htmlBody, "{{subject}}", subject)
	htmlBody = strings.ReplaceAll(htmlBody, "{{body}}", strings.ReplaceAll(m.Body, "\n", "<br>\n"))
	htmlBody = strings.ReplaceAll(htmlBody, "{{code}}", code)
	htmlBody = strings.ReplaceAll(htmlBody, "{{note}}", strings.ReplaceAll(note, "\n", "<br>\n"))
	htmlBody = strings.ReplaceAll(htmlBody, "{{copyright}}", copyright)

	return
}
