package customers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"example.com/app/internal/platform/httpx"
)

type listInput struct {
	Search string `query:"search" maxLength:"254" doc:"Part of a name or email, in any letter case"`
	After  string `query:"after" doc:"The next value of the page before"`
}

type listOutput struct{ Body CustomerPage }

type createInput struct{ Body NewCustomer }

type getInput struct {
	ID uuid.UUID `path:"id" format:"uuid"`
}

type customerOutput struct{ Body Customer }

// RegisterHTTP adds the module's operations to the API.
func RegisterHTTP(a *httpx.API, s *Service) {
	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "list-customers",
		Method:      http.MethodGet,
		Path:        "/api/customers",
		Summary:     "List customers, newest first",
	}, func(ctx context.Context, in *listInput) (*listOutput, error) {
		page, err := s.List(ctx, in.Search, in.After)
		return &listOutput{page}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID:   "create-customer",
		Method:        http.MethodPost,
		Path:          "/api/customers",
		Summary:       "Create a customer",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createInput) (*customerOutput, error) {
		customer, err := s.Create(ctx, in.Body)
		return &customerOutput{customer}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "get-customer",
		Method:      http.MethodGet,
		Path:        "/api/customers/{id}",
		Summary:     "Get a customer",
	}, func(ctx context.Context, in *getInput) (*customerOutput, error) {
		customer, err := s.Get(ctx, in.ID)
		return &customerOutput{customer}, err
	})
}
