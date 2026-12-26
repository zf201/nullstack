package customers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/platform/httpx"
)

// What the operations take and answer. Their tags are the rules for a request, which is
// refused before a function below runs, and the web client is generated from them.
type listInput struct {
	CustomerFilter
	After string `query:"after" doc:"The next value of the page before"`
}

type listOutput struct{ Body CustomerPage }

type createInput struct{ Body NewCustomer }

type updateInput struct {
	httpx.ByID
	Body CustomerEdit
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
		page, err := s.List(ctx, in.CustomerFilter, in.After)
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
	}, func(ctx context.Context, in *httpx.ByID) (*customerOutput, error) {
		customer, err := s.Get(ctx, in.ID)
		return &customerOutput{customer}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "update-customer",
		Method:      http.MethodPut,
		Path:        "/api/customers/{id}",
		Summary:     "Change a customer",
	}, func(ctx context.Context, in *updateInput) (*customerOutput, error) {
		customer, err := s.Update(ctx, in.ID, in.Body)
		return &customerOutput{customer}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "delete-customer",
		Method:      http.MethodDelete,
		Path:        "/api/customers/{id}",
		Summary:     "Delete a customer for good",
	}, func(ctx context.Context, in *httpx.ByID) (*httpx.NoContent, error) {
		return nil, s.Delete(ctx, in.ID)
	})
}
