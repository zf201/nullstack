package users

import (
	"fmt"

	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// Neither mail repeats what somebody typed in the form, such as the name: anybody can
// have these sent to anybody, and would use them to send texts of their own. The code
// is not in the subject, because mail servers log subjects.

// codeMail has the code in two halves, alone on a line, where CodeInput of the web app
// finds it when somebody pastes the whole mail.
func codeMail(m waitingMail) mail.Message {
	works := fmt.Sprintf("It works for %.0f minutes, in the browser where you asked for it.", max(1, m.left.Minutes()))
	return mail.New(m.email, "Your code for "+settings.AppName,
		mail.Preview(works), // not the code, which a locked phone would show
		mail.Title("Your code for "+settings.AppName),
		mail.Code(m.code[:codeLength/2]+"-"+m.code[codeLength/2:]),
		mail.Text(works),
		mail.Note("If you did not ask for it, you can ignore this mail. Do not give the code to anybody."))
}

// noAccountMail tells the owner of an address what the page must not say: that it has no
// account.
func noAccountMail(email, baseURL string) mail.Message {
	return mail.New(email, "No account for this address at "+settings.AppName,
		mail.Title("This address has no account"),
		mail.Text("Somebody wants to sign in to "+settings.AppName+" with this address, but it has no account."),
		mail.Text("If it was you, sign up, or sign in with another address."),
		mail.Button("Sign up", baseURL+"/sign-up"),
		mail.Note("If it was not you, you can ignore this mail."))
}
