package data

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func rankedNames(ranked []*SpotInfoResult) []string {
	var names []string
	for _, r := range ranked {
		names = append(names, r.ComputeSize+"@"+r.Location)
	}
	return names
}

func TestRankSpotChoices(t *testing.T) {
	ranked := rankSpotChoices(&spotChoiceArgs{
		spotPricings: map[string][]spotPricingResult{
			"eastus": {
				{ComputeSize: "small", Location: "eastus", Price: 0.1},
				{ComputeSize: "big", Location: "eastus", Price: 0.9},
			},
			"westus": {
				{ComputeSize: "small", Location: "westus", Price: 0.2},
				{ComputeSize: "evicted", Location: "westus", Price: 0.01},
			},
			"uksouth": {{ComputeSize: "small", Location: "uksouth", Price: 0.2}},
		},
		evictionRates: map[string][]evictionRateResult{
			// Sizes come with different case depending on the source
			"eastus": {
				{ComputeSize: "Small", Location: "eastus", EvictionRate: "5-10"},
				{ComputeSize: "big", Location: "eastus", EvictionRate: "0-5"},
			},
			"westus":  {{ComputeSize: "small", Location: "westus", EvictionRate: "0-5"}},
			"uksouth": {{ComputeSize: "small", Location: "uksouth", EvictionRate: "5-10"}},
		},
	})
	want := []string{"small@eastus", "small@westus", "small@uksouth", "big@eastus"}
	if got := rankedNames(ranked); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if ranked[0].EvictionRate != "5-10" {
		t.Fatalf("eviction rate of another size: %q", ranked[0].EvictionRate)
	}
}

func TestRankSpotChoicesWithoutEvictionRates(t *testing.T) {
	ranked := rankSpotChoices(&spotChoiceArgs{
		spotPricings: map[string][]spotPricingResult{
			"eastus": {
				{ComputeSize: "small", Price: 0.1},
				{ComputeSize: "big", Price: 0.9},
			},
			"westus":  {{ComputeSize: "big", Price: 0.8}},
			"uksouth": {},
		},
	})
	got := rankedNames(ranked)
	// The cheapest sizes of both locations go first, in random order
	slices.Sort(got[:2])
	if want := []string{"big@westus", "small@eastus", "big@eastus"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSpotCandidatesNext(t *testing.T) {
	increase := 50
	var checked []string
	s := &SpotCandidates{
		ranked: []*SpotInfoResult{
			{ComputeSize: "a", Location: "eastus", Price: 1},
			{ComputeSize: "b", Location: "westus", Price: 2},
			{ComputeSize: "c", Location: "uksouth", Price: 4},
		},
		usable: func(_ context.Context, c *SpotInfoResult) (bool, error) {
			checked = append(checked, c.ComputeSize)
			return c.ComputeSize != "a", nil
		},
		priceIncreaseRate: &increase,
	}
	sr, err := s.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sr.ComputeType[0] != "b" || sr.HostingPlace != "westus" || sr.Price != 3 {
		t.Fatalf("unexpected option %+v", sr)
	}
	if !slices.Equal(checked, []string{"a", "b"}) {
		t.Fatalf("options checked before they are needed: %v", checked)
	}
	if sr, err = s.Next(context.Background()); err != nil || sr.ComputeType[0] != "c" {
		t.Fatalf("got %+v, %v", sr, err)
	}
	if _, err = s.Next(context.Background()); !errors.Is(err, ErrNoSpotCandidates) {
		t.Fatalf("got %v, want ErrNoSpotCandidates", err)
	}
}

func TestSpotCandidatesNextReturnsCheckErrors(t *testing.T) {
	cause := errors.New("list SKUs failed")
	s := &SpotCandidates{
		ranked: []*SpotInfoResult{{ComputeSize: "a"}},
		usable: func(context.Context, *SpotInfoResult) (bool, error) { return false, cause },
	}
	if _, err := s.Next(context.Background()); !errors.Is(err, cause) {
		t.Fatalf("got %v, want %v", err, cause)
	}
}
