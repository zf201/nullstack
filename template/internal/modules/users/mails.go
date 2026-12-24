package users

import (
	"fmt"
	"strings"

	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// Neither mail repeats what somebody typed in the form, such as the name: anybody can
// have these sent to anybody, and would use them to send texts of their own. The code
// is not in the subject, because mail servers log subjects.

func codeMail(email, code string) mail.Message {
	return mail.Message{
		To:      email,
		Subject: "Your code for " + settings.AppName,
		Text: fmt.Sprintf(`Your code for %s is

%s-%s

It works for %.0f minutes, in the browser where you asked for it.

If you did not ask for it, you can ignore this mail. Do not give the code to anybody.
`, settings.AppName, code[:codeLength/2], code[codeLength/2:], settings.SignInCodeTTL.Minutes()),
	}
}

func noAccountMail(email, baseURL string) mail.Message {
	return mail.Message{
		To:      email,
		Subject: "No account for this address at " + settings.AppName,
		Text: fmt.Sprintf(`Somebody wants to sign in to %s with this address, but it has no account.

If it was you, sign up here, or sign in with another address:
%s/sign-up

If it was not you, you can ignore this mail.
`, settings.AppName, strings.TrimRight(baseURL, "/")),
	}
}
