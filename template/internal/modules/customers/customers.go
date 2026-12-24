// Package customers keeps the people and companies the app's users work for.
package customers

import (
	"time"

	"github.com/google/uuid"
)

// Customer is a saved customer.
type Customer struct {
	ID        uuid.UUID `json:"id" format:"uuid"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewCustomer is what it takes to create a customer.
type NewCustomer struct {
	Name  string `json:"name" minLength:"1" maxLength:"200"`
	Email string `json:"email" format:"email" maxLength:"254"`
}

// CustomerPage is one part of the list. Next is the position to continue after,
// and empty on the last page. The name repeats the module's, because the API has
// one set of type names for all modules.
type CustomerPage struct {
	Items []Customer `json:"items" nullable:"false"`
	Next  string     `json:"next,omitempty"`
}
