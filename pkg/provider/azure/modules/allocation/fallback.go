package allocation

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/redhat-developer/mapt/pkg/manager"
	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	"github.com/redhat-developer/mapt/pkg/provider/azure/data"
	"github.com/redhat-developer/mapt/pkg/util/logging"
)

// maxSpotAttempts is the number of spot options tried on a single create
const maxSpotAttempts = 5

// spotCapacityError matches the Azure errors for a size and location which can not be
// allocated right now. OperationNotAllowed is also used for quota errors, so it only
// counts when it is about the spot max price.
var spotCapacityError = regexp.MustCompile(
	`\b(SkuNotAvailable|AllocationFailed|ZonalAllocationFailed|OverconstrainedAllocationRequest|OverconstrainedZonalAllocationRequest)\b` +
		`|(?is:\bOperationNotAllowed\b.{0,300}\bmax price\b)`)

func isSpotCapacityError(err error) bool {
	return err != nil && spotCapacityError.MatchString(err.Error())
}

// UpStack deploys the stack. If ar is a spot allocation and Azure has no capacity for it,
// the resources are destroyed and the stack is deployed again with the next spot option.
// ar is updated in place, so the DeployFunc of the stack must read the allocation from it.
func UpStack(mCtx *mc.Context, stack manager.Stack, ar *AllocationResult) (auto.UpResult, error) {
	up := func() (auto.UpResult, error) { return manager.UpStack(mCtx, stack) }
	if ar.spotCandidates == nil {
		return up()
	}
	// Going to the next option destroys the stack resources. Never do that on a stack
	// which was there before this create, as it may hold a running machine.
	exists, err := manager.StackExists(mCtx, stack)
	if err != nil {
		return auto.UpResult{}, fmt.Errorf("failed to check stack: %w", err)
	}
	if exists {
		logging.Debugf("stack %s already exists, only one spot option will be tried", stack.StackName)
		return up()
	}
	return upWithSpotFallback(mCtx.Context(), ar, up,
		func() error {
			s, err := manager.SelectStackForDestroy(mCtx, stack)
			if err != nil {
				return err
			}
			return manager.DestroySelectedStack(mCtx, s, manager.DestroyOptions{KeepStack: true})
		})
}

func upWithSpotFallback(ctx context.Context, ar *AllocationResult,
	up func() (auto.UpResult, error), cleanup func() error) (auto.UpResult, error) {
	for attempt := 1; ; attempt++ {
		result, err := up()
		if !isSpotCapacityError(err) {
			return result, err
		}
		if attempt == maxSpotAttempts {
			return result, fmt.Errorf("no spot capacity after trying %d options: %w", attempt, err)
		}
		next, nextErr := nextSpotAllocation(ctx, ar.spotCandidates, ar.ImageRef)
		if errors.Is(nextErr, data.ErrNoSpotCandidates) {
			return result, fmt.Errorf("no spot capacity after trying %d options, there are no more: %w", attempt, err)
		}
		if nextErr != nil {
			return result, errors.Join(err, fmt.Errorf("failed to get the next spot option: %w", nextErr))
		}
		logging.Warnf("no spot capacity for %s in %s, trying %s in %s (attempt %d of %d)",
			ar.ComputeSizes[0], *ar.Location, next.ComputeSizes[0], *next.Location, attempt+1, maxSpotAttempts)
		if cleanupErr := cleanup(); cleanupErr != nil {
			return result, errors.Join(err, fmt.Errorf("failed to clean up before the next spot option: %w", cleanupErr))
		}
		*ar = *next
	}
}
