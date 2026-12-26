// Package customers keeps the people and companies the app's users work for.
//
// It is the module to copy patterns from, and null make module writes others like it.
// This file has the types of the API, service.go the rules, queries.sql the SQL, http.go
// the operations, and jobs.go what is done later. cmd/app/app.go connects them.
package customers

import (
	"time"

	"github.com/google/uuid"
)

// Status says how far the business with a customer is. The API accepts only what the
// enum tags list, and the table only what its CHECK does.
type Status string

const (
	StatusLead   Status = "lead"
	StatusActive Status = "active"
	StatusFormer Status = "former"
)

// Customer is a saved customer.
type Customer struct {
	ID        uuid.UUID `json:"id" format:"uuid"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Status    Status    `json:"status" enum:"lead,active,former"`
	Notes     string    `json:"notes"`
	Version   int32     `json:"version" doc:"Counts the changes; an edit sends back the one it started from"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewCustomer is what it takes to create a customer, who is then a lead.
type NewCustomer struct {
	Name  string `json:"name" minLength:"1" maxLength:"200"`
	Email string `json:"email" format:"email" maxLength:"254"`
	Notes string `json:"notes,omitempty" maxLength:"2000"`
}

// CustomerEdit replaces everything that can be changed in a customer. Every field is
// required, so that a client that does not know one of them cannot erase it. Version
// is the one that the user saw.
type CustomerEdit struct {
	Name    string `json:"name" minLength:"1" maxLength:"200"`
	Email   string `json:"email" format:"email" maxLength:"254"`
	Status  Status `json:"status" enum:"lead,active,former"`
	Notes   string `json:"notes" maxLength:"2000"`
	Version int32  `json:"version"`
}

// CustomerFilter says which customers a list has. The zero value means all.
type CustomerFilter struct {
	Search string `query:"search" maxLength:"254" doc:"Part of a name or email, in any letter case"`
	Status Status `query:"status" enum:"lead,active,former"`
}

// CustomerPage is one part of the list. Next is the position to continue after,
// and empty on the last page. The name repeats the module's, because the API has
// one set of type names for all modules.
type CustomerPage struct {
	Items []Customer `json:"items" nullable:"false"`
	Next  string     `json:"next,omitempty"`
}
