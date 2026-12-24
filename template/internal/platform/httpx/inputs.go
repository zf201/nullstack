package httpx

import "github.com/google/uuid"

// ByID is the input of an operation on one thing, with a path that ends in {id}.
// Embed it in an input that also has a Body.
type ByID struct {
	ID uuid.UUID `path:"id" format:"uuid"`
}

// NoContent is the output of an operation that has nothing to say when it worked,
// such as a DELETE. The status is then 204.
type NoContent struct{}
