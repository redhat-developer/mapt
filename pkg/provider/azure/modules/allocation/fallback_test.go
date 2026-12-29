package allocation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	spotTypes "github.com/redhat-developer/mapt/pkg/provider/api/spot"
	"github.com/redhat-developer/mapt/pkg/provider/azure/data"
)

func TestIsSpotCapacityError(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"none", nil, false},
		{"sku", errors.New(`failed to update stack: stdout: Status=409 Code="SkuNotAvailable" Message="The requested VM size is not available"`), true},
		{"allocation", errors.New(`Code="AllocationFailed"`), true},
		{"zonal", errors.New(`"code": "ZonalAllocationFailed"`), true},
		{"overconstrained", errors.New(`ERROR CODE: OverconstrainedAllocationRequest`), true},
		{"overconstrained-zonal", errors.New(`ERROR CODE: OverconstrainedZonalAllocationRequest`), true},
		{"max-price", errors.New("Code=\"OperationNotAllowed\" Message=\"Unable to perform operation 'Create VM' since\nthe provided max price '0.01 USD' is lower than the current spot price\""), true},
		{"quota", errors.New(`Code="OperationNotAllowed" Message="Operation could not be completed as it results in exceeding approved LowPriorityCores quota"`), false},
		{"auth", errors.New(`Code="AuthorizationFailed"`), false},
		{"other-code", errors.New(`Code="NetworkAllocationFailedPermanently"`), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSpotCapacityError(tt.err); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

type fakeCandidates struct {
	left int
	n    int
	err  error
}

func (f *fakeCandidates) Next(context.Context) (*spotTypes.SpotResults, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.left == 0 {
		return nil, data.ErrNoSpotCandidates
	}
	f.left--
	f.n++
	return &spotTypes.SpotResults{
		ComputeType:  []string{fmt.Sprintf("size%d", f.n)},
		HostingPlace: fmt.Sprintf("location%d", f.n),
		Price:        float64(f.n),
	}, nil
}

func TestUpWithSpotFallback(t *testing.T) {
	capacity := errors.New(`Code="SkuNotAvailable"`)
	other := errors.New(`Code="AuthorizationFailed"`)
	cleanupFailed := errors.New("destroy failed")
	listFailed := errors.New("list failed")
	for _, tt := range []struct {
		name       string
		candidates int
		ups        []error // result of each deploy, the last one repeats
		nextErr    error
		cleanupErr error
		wantEvents []string
		wantErrs   []error
		wantMsg    string
	}{
		{name: "first-works", candidates: 3, ups: []error{nil},
			wantEvents: []string{"up size1"}},
		{name: "third-works", candidates: 3, ups: []error{capacity, capacity, nil},
			wantEvents: []string{"up size1", "cleanup", "up size2", "cleanup", "up size3"}},
		{name: "other-error-stops", candidates: 3, ups: []error{capacity, other},
			wantEvents: []string{"up size1", "cleanup", "up size2"}, wantErrs: []error{other}},
		{name: "no-more-options", candidates: 2, ups: []error{capacity},
			wantEvents: []string{"up size1", "cleanup", "up size2"},
			wantErrs:   []error{capacity}, wantMsg: "after trying 2 options"},
		{name: "attempts-limit", candidates: 20, ups: []error{capacity},
			wantEvents: []string{"up size1", "cleanup", "up size2", "cleanup", "up size3", "cleanup", "up size4", "cleanup", "up size5"},
			wantErrs:   []error{capacity}, wantMsg: "after trying 5 options"},
		{name: "cleanup-fails", candidates: 3, ups: []error{capacity}, cleanupErr: cleanupFailed,
			wantEvents: []string{"up size1", "cleanup"}, wantErrs: []error{capacity, cleanupFailed}},
		{name: "next-fails", candidates: 3, ups: []error{capacity}, nextErr: listFailed,
			wantEvents: []string{"up size1"}, wantErrs: []error{capacity, listFailed}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidates := &fakeCandidates{left: tt.candidates}
			image := &data.ImageReference{Sku: "sku"}
			ar, err := nextSpotAllocation(context.Background(), candidates, image)
			if err != nil {
				t.Fatal(err)
			}
			candidates.err = tt.nextErr
			var events []string
			ups := 0
			_, err = upWithSpotFallback(context.Background(), ar,
				func() (auto.UpResult, error) {
					// Reads ar as the deployers do
					n := strings.TrimPrefix(ar.ComputeSizes[0], "size")
					if *ar.Location != "location"+n || fmt.Sprint(*ar.Price) != n || ar.ImageRef != image {
						t.Fatalf("allocation mixes options: %+v", ar)
					}
					events = append(events, "up "+ar.ComputeSizes[0])
					upErr := tt.ups[min(ups, len(tt.ups)-1)]
					ups++
					return auto.UpResult{}, upErr
				},
				func() error {
					events = append(events, "cleanup")
					return tt.cleanupErr
				})
			if !slices.Equal(events, tt.wantEvents) {
				t.Fatalf("got %v, want %v", events, tt.wantEvents)
			}
			if (err != nil) != (len(tt.wantErrs) > 0) {
				t.Fatalf("unexpected error %v", err)
			}
			for _, want := range tt.wantErrs {
				if !errors.Is(err, want) {
					t.Fatalf("got %v, want %v", err, want)
				}
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("got %v, want %q", err, tt.wantMsg)
			}
		})
	}
}
