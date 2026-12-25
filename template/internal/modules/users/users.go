// Package users keeps the people who use the app: their accounts, how they sign in
// with a code from a mail, and who is signed in. Every user is only a user: there are
// no roles.
package users

import (
	"time"

	"github.com/google/uuid"
)

// User is somebody with an account.
type User struct {
	ID        uuid.UUID `json:"id" format:"uuid"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewUser is what it takes to sign up.
type NewUser struct {
	Name  string `json:"name" minLength:"1" maxLength:"100"`
	Email string `json:"email" format:"email" maxLength:"254"`
}

// ProfileEdit is what people can change in their own account.
type ProfileEdit struct {
	Name string `json:"name" minLength:"1" maxLength:"100"`
}

// Origin says from where somebody asks for a code, for the limits.
type Origin struct {
	Network string // the IP address, or the part of it that one customer of a provider has
	Known   string // what SignedIn.Known was when somebody last signed in in this browser
}

// SignedIn is what somebody has after the right code. The two texts are secrets for the
// browser.
type SignedIn struct {
	User    User
	Session string
	Known   string
}
