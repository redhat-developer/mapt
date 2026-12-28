package data

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"text/template"

	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	spot "github.com/redhat-developer/mapt/pkg/provider/api/spot"
	"github.com/redhat-developer/mapt/pkg/util"
	"github.com/redhat-developer/mapt/pkg/util/logging"
	utilMaps "github.com/redhat-developer/mapt/pkg/util/maps"
	utilSlices "github.com/redhat-developer/mapt/pkg/util/slices"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resourcegraph/armresourcegraph"
	hostingPlaces "github.com/redhat-developer/mapt/pkg/provider/util/hosting-places"
)

const (
	querySpotPrice = "SpotResources | where type =~ 'microsoft.compute/skuspotpricehistory/ostype/location' " +
		"and sku.name in~ ({{range $index, $v := .ComputeSizes}}{{if $index}},{{end}}'{{$v}}'{{end}}) and properties.osType =~ '{{.OSType}}'" +
		"and location in~ ({{range $index, $l := .Locations}}{{if $index}},{{end}}'{{$l}}'{{end}}) " +
		"| project skuName=tostring(sku.name),osType=tostring(properties.osType)," +
		"location,latestSpotPriceUSD=todouble(properties.spotPrices[0].priceUSD)" +
		"| order by latestSpotPriceUSD asc"

	queryEvictionRate = "SpotResources | where type =~ 'microsoft.compute/skuspotevictionrate/location' " +
		"and sku.name in~ ({{range $index, $v := .ComputeSizes}}{{if $index}},{{end}}'{{$v}}'{{end}})" +
		"and location in~ ({{range $index, $l := .Locations}}{{if $index}},{{end}}'{{$l}}'{{end}}) " +
		"and tostring(properties.evictionRate) in~ ({{range $index, $e := .AllowedER}}{{if $index}},{{end}}'{{$e}}'{{end}}) " +
		"| project skuName=tostring(sku.name),location,spotEvictionRate=tostring(properties.evictionRate) "
)

type SpotSelector struct{}

func NewSpotSelector() *SpotSelector { return &SpotSelector{} }

func (c *SpotSelector) Select(mCtx *mc.Context,
	args *spot.SpotRequestArgs) (*spot.SpotResults, error) {
	return getSpotInfo(mCtx, args)
}

func getSpotInfo(mCtx *mc.Context, args *spot.SpotRequestArgs) (*spot.SpotResults, error) {
	var err error
	css := args.ComputeRequest.ComputeSizes
	if len(css) == 0 {
		css, err =
			NewComputeSelector().Select(mCtx.Context(), args.ComputeRequest)
		if err != nil {
			return nil, err
		}
	}
	return SpotInfo(mCtx,
		&SpotInfoArgs{
			ComputeSizes:      css,
			OSType:            osType(args.OS),
			ExcludedLocations: args.SpotParams.ExcludedHostingPlaces,
			SpotTolerance:     &args.SpotParams.Tolerance,
		})
}

type SpotInfoArgs struct {
	ComputeSizes          []string
	ImageRef              *ImageReference
	OSType                string
	ExcludedLocations     []string
	SpotTolerance         *spot.Tolerance
	SpotPriceIncreaseRate *int
}

type SpotInfoResult struct {
	ComputeSize  string  `json:"skuName"`
	Location     string  `json:"location"`
	Price        float64 `json:"latestSpotPriceUSD"`
	EvictionRate string  `json:"evictionRate"`
}

// var ErrEvictionRatesEmtpyData = fmt.Errorf("error eviction rates are returning empty")

// ErrNoSpotCandidates is returned when there are no more spot options to try
var ErrNoSpotCandidates = errors.New("no good choice was found")

// SpotCandidates walks the spot options from best to worst. Checking if an option
// is usable requires listing SKUs, so it is only done when the option is requested.
type SpotCandidates struct {
	ranked            []*SpotInfoResult
	usable            func(ctx context.Context, c *SpotInfoResult) (bool, error)
	priceIncreaseRate *int
}

// Next returns the best option not returned yet, or ErrNoSpotCandidates
func (s *SpotCandidates) Next(ctx context.Context) (*spot.SpotResults, error) {
	for len(s.ranked) > 0 {
		c := s.ranked[0]
		s.ranked = s.ranked[1:]
		ok, err := s.usable(ctx, c)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		sr := &spot.SpotResults{
			ComputeType:  []string{c.ComputeSize},
			HostingPlace: c.Location,
			Price:        spot.SafePrice(c.Price, s.priceIncreaseRate),
		}
		logging.Debugf("Spot data: %v, current price %.2f, eviction rate %s",
			*sr, c.Price, c.EvictionRate)
		return sr, nil
	}
	return nil, ErrNoSpotCandidates
}

// This function will return the best spot option
func SpotInfo(mCtx *mc.Context, args *SpotInfoArgs) (*spot.SpotResults, error) {
	candidates, err := GetSpotCandidates(mCtx, args)
	if err != nil {
		return nil, err
	}
	sr, err := candidates.Next(mCtx.Context())
	if err != nil {
		return nil, fmt.Errorf("couldn't find the best price for instance types %v: %w", args.ComputeSizes, err)
	}
	return sr, nil
}

// GetSpotCandidates returns the spot options matching the request, best first
func GetSpotCandidates(mCtx *mc.Context, args *SpotInfoArgs) (*SpotCandidates, error) {
	if args.SpotTolerance == nil {
		args.SpotTolerance = &spot.DefaultTolerance
	}
	locations, err := filterLocations(mCtx, args)
	if err != nil {
		return nil, err
	}
	clientFactory, err := getGraphClientFactory()
	if err != nil {
		return nil, err
	}
	allEvictionRates, err := checkEvictionRates(mCtx.Context(), locations,
		checkEvictionRatesArgs{
			ctx:           mCtx.Context(),
			computeSizes:  args.ComputeSizes,
			clientFactory: clientFactory,
			allowedER:     allowedER(*args.SpotTolerance),
		})
	if err != nil {
		return nil, err
	}
	evictionRates, err := hostingPlaces.RunOnHostingPlaces(locations,
		evictionRatesArgs{
			evr: allEvictionRates,
		},
		evictionRatesAsync)
	if err != nil {
		return nil, err
	}
	// If eviction rates info is available only locations with
	// information will be processed for price
	if len(evictionRates) > 0 {
		locations = utilMaps.Keys(evictionRates)
	}
	// prices
	allSpotPricings, err := checkSpotPricing(mCtx.Context(), mCtx, locations,
		checkSpotPricingArgs{
			ctx:           mCtx.Context(),
			computeSizes:  args.ComputeSizes,
			clientFactory: clientFactory,
			osType:        args.OSType,
		})
	if err != nil {
		return nil, err
	}
	spotPricings, err := hostingPlaces.RunOnHostingPlaces(locations,
		spotPricingArgs{
			sp: allSpotPricings,
		},
		spotPricingAsync)
	if err != nil {
		return nil, err
	}
	diskControllerType := ""
	if args.ImageRef != nil {
		diskControllerType = args.ImageRef.DiskControllerType
	}
	return &SpotCandidates{
		ranked: rankSpotChoices(
			&spotChoiceArgs{
				evictionRates: evictionRates,
				spotPricings:  spotPricings,
			}),
		usable: func(ctx context.Context, c *SpotInfoResult) (bool, error) {
			return isSpotChoiceUsable(ctx, c, diskControllerType)
		},
		priceIncreaseRate: args.SpotPriceIncreaseRate,
	}, nil
}

type evictionRateSpec struct {
	spot.Tolerance
	value string
}

// Ordered list of eviction rates
var evictionRates = []evictionRateSpec{
	{spot.Lowest, "0-5"},
	{spot.Low, "5-10"},
	{spot.Medium, "10-15"},
	{spot.High, "15-20"},
	{spot.Highest, "20+"},
}

var evictionRatesToInt = map[string]int{
	"0-5":   0,
	"5-10":  1,
	"10-15": 2,
	"15-20": 3,
	"20+":   4,
}

// filter locations suitable for running mapt targets on spot instances
func filterLocations(mCtx *mc.Context, args *SpotInfoArgs) ([]string, error) {
	// Get all available locations for subscription allowing PublicIPs
	locations, err := LocationsBySupportedResourceType(mCtx.Context(), RTPublicIPAddresses)
	if err != nil {
		return nil, err
	}
	if len(args.ExcludedLocations) > 0 {
		locations = util.ArrayFilter(locations,
			func(location string) bool {
				return !slices.Contains(args.ExcludedLocations, location)
			})
	}
	if args.ImageRef != nil {
		locationsWithImage, err := hostingPlaces.RunOnHostingPlaces(locations,
			imageOfferedArgs{
				ir:  *args.ImageRef,
				ctx: mCtx.Context(),
			},
			isImageOfferedAsync)
		if err != nil {
			return nil, err
		}
		locations = utilMaps.KeysFiltered(locationsWithImage, func(v bool) bool { return v })
	}
	if len(locations) == 0 {
		return nil, fmt.Errorf("no locations to look for machines using current parameters")
	}
	return locations, nil
}

type imageOfferedArgs struct {
	ir  ImageReference
	ctx context.Context
}

// This will check if image is offered in an async way
func isImageOfferedAsync(location string, args imageOfferedArgs, c chan hostingPlaces.HostingPlaceData[bool]) {
	err := IsImageOffered(args.ctx,
		ImageRequest{
			Region:         location,
			ImageReference: args.ir,
		})
	if err != nil {
		logging.Error(err)
	}
	c <- hostingPlaces.HostingPlaceData[bool]{
		Region: location,
		Value:  err == nil}
}

func allowedER(spotTolerance spot.Tolerance) []string {
	idx := slices.IndexFunc(evictionRates,
		func(e evictionRateSpec) bool {
			return e.Tolerance == spotTolerance
		})
	return util.ArrayConvert(
		evictionRates[:idx+1],
		func(e evictionRateSpec) string {
			return e.value
		})
}

type checkEvictionRatesArgs struct {
	ctx           context.Context
	clientFactory *armresourcegraph.ClientFactory
	computeSizes  []string
	allowedER     []string
	// capacity     int32
}

type evictionRatesArgs struct {
	evr map[string][]evictionRateResult
}

type evictionRateResult struct {
	ComputeSize  string `json:"skuName"`
	Location     string `json:"location"`
	EvictionRate string `json:"spotEvictionRate"`
}

type queryERData struct {
	ComputeSizes []string
	Locations    []string
	AllowedER    []string
}

func checkEvictionRates(ctx context.Context, locations []string, args checkEvictionRatesArgs) (map[string][]evictionRateResult, error) {
	tmpl, err := template.New("graphQuery").Parse(queryEvictionRate)
	if err != nil {
		return nil, err
	}
	buffer := new(bytes.Buffer)
	err = tmpl.Execute(buffer, queryERData{
		ComputeSizes: args.computeSizes,
		Locations:    locations,
		AllowedER:    args.allowedER,
	})
	if err != nil {
		return nil, err
	}
	evrr := buffer.String()
	qr, err := args.clientFactory.NewClient().Resources(ctx,
		armresourcegraph.QueryRequest{
			Query: to.Ptr(evrr),
		},
		nil)
	if err != nil {
		return nil, err
	}
	var results []evictionRateResult
	for _, r := range qr.Data.([]interface{}) {
		rJSON, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		rStruct := evictionRateResult{}
		if err := json.Unmarshal(rJSON, &rStruct); err != nil {
			return nil, err
		}
		results = append(results, rStruct)
	}
	return utilSlices.Split(
		results,
		func(e evictionRateResult) string {
			return e.Location
		}), nil
}

// This will get evictionrates grouped on map per region
// only scores over tolerance will be added
func evictionRatesAsync(location string, args evictionRatesArgs, c chan hostingPlaces.HostingPlaceData[[]evictionRateResult]) {
	results := args.evr[location]
	// Order by eviction rate
	slices.SortFunc(results,
		func(a, b evictionRateResult) int {
			return int(
				evictionRatesToInt[a.EvictionRate] - evictionRatesToInt[b.EvictionRate])
		})
	c <- hostingPlaces.HostingPlaceData[[]evictionRateResult]{
		Region: location,
		Value:  results}
}

type checkSpotPricingArgs struct {
	ctx           context.Context
	clientFactory *armresourcegraph.ClientFactory
	computeSizes  []string
	osType        string
	// capacity     int32
}

type spotPricingArgs struct {
	sp map[string][]spotPricingResult
}

type spotPricingResult struct {
	ComputeSize string  `json:"skuName"`
	OSType      string  `json:"osType"`
	Location    string  `json:"location"`
	Price       float64 `json:"latestSpotPriceUSD"`
}

type querySpotPriceData struct {
	ComputeSizes []string
	Locations    []string
	OSType       string
}

// This function will return a slice of values with price ordered from minor prices to major
func checkSpotPricing(ctx context.Context, mCtx *mc.Context, locations []string, args checkSpotPricingArgs) (map[string][]spotPricingResult, error) {
	tmpl, err := template.New("graphQuery").Parse(querySpotPrice)
	if err != nil {
		return nil, err
	}
	buffer := new(bytes.Buffer)
	err = tmpl.Execute(buffer, querySpotPriceData{
		ComputeSizes: args.computeSizes,
		Locations:    locations,
		OSType:       args.osType,
	})
	if err != nil {
		return nil, err
	}
	spr := buffer.String()
	qr, err := args.clientFactory.NewClient().Resources(ctx,
		armresourcegraph.QueryRequest{
			Query: to.Ptr(spr),
		},
		nil)
	if err != nil {
		return nil, err
	}
	var results []spotPricingResult
	for _, r := range qr.Data.([]interface{}) {
		rJSON, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		rStruct := spotPricingResult{}
		if err := json.Unmarshal(rJSON, &rStruct); err != nil {
			return nil, err
		}
		if mCtx.Debug() {
			logging.Debugf("Found ComputeSize %s at Location %s with spot price %.2f",
				string(rStruct.ComputeSize), rStruct.Location, rStruct.Price)
		}
		results = append(results, rStruct)
	}
	if len(results) == 0 {
		return checkSpotPricingRetailAPI(ctx, mCtx, locations, args)
	}
	return utilSlices.Split(
		results,
		func(s spotPricingResult) string {
			return s.Location
		}), nil
}

// This function will return a slice of values with price ordered from minor prices to major
func spotPricingAsync(location string, args spotPricingArgs, c chan hostingPlaces.HostingPlaceData[[]spotPricingResult]) {
	results := args.sp[location]
	// Order by price
	if len(results) > 0 {
		utilSlices.SortbyFloat(results,
			func(s spotPricingResult) float64 {
				return s.Price
			})
	}
	c <- hostingPlaces.HostingPlaceData[[]spotPricingResult]{
		Region: location,
		Value:  results}
}

type spotChoiceArgs struct {
	evictionRates map[string][]evictionRateResult
	spotPricings  map[string][]spotPricingResult
}

// rankSpotChoices crosses prices with eviction rates and returns every size and
// location within the tolerance, ordered by price and then by eviction rate
func rankSpotChoices(args *spotChoiceArgs) []*SpotInfoResult {
	// Fix random error with graphql query not giving information for eviction rates
	if len(args.evictionRates) == 0 {
		return rankOnlyByPrices(args.spotPricings)
	}
	var ranked []*SpotInfoResult
	for l, pss := range args.spotPricings {
		for _, ps := range pss {
			// Eviction rates are given per size, and only the ones within
			// the tolerance are listed
			idx := slices.IndexFunc(args.evictionRates[l],
				func(evr evictionRateResult) bool {
					return strings.EqualFold(evr.ComputeSize, ps.ComputeSize)
				})
			if idx != -1 {
				ranked = append(ranked, &SpotInfoResult{
					Location:     l,
					Price:        ps.Price,
					ComputeSize:  ps.ComputeSize,
					EvictionRate: args.evictionRates[l][idx].EvictionRate,
				})
			}
		}
	}
	slices.SortFunc(ranked, func(a, b *SpotInfoResult) int {
		return cmp.Or(
			cmp.Compare(a.Price, b.Price),
			cmp.Compare(evictionRatesToInt[a.EvictionRate], evictionRatesToInt[b.EvictionRate]),
			cmp.Compare(a.Location, b.Location),
			cmp.Compare(a.ComputeSize, b.ComputeSize))
	})
	return ranked
}

// This is a fallback function in case we need to get an option only based in price.
// The cheapest size of each location goes first, then the second cheapest of each, and
// so on. Each group is in random order to add some type of distribution across the
// locations. Prices are expected to be ordered.
func rankOnlyByPrices(s map[string][]spotPricingResult) []*SpotInfoResult {
	var ranked []*SpotInfoResult
	for i := 0; ; i++ {
		var group []*SpotInfoResult
		for location, prices := range s {
			if i < len(prices) {
				group = append(group,
					&SpotInfoResult{
						ComputeSize: prices[i].ComputeSize,
						Location:    location,
						Price:       prices[i].Price,
					})
			}
		}
		if len(group) == 0 {
			return ranked
		}
		rand.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
		ranked = append(ranked, group...)
	}
}

// isSpotChoiceUsable checks the size is offered on the location and, when the image
// requires a disk controller type, that the size supports it
func isSpotChoiceUsable(ctx context.Context, c *SpotInfoResult, diskControllerType string) (bool, error) {
	offered, err := IsVMSizeOfferedByLocation(ctx, c.ComputeSize, c.Location)
	if err != nil {
		logging.Error(err)
		return false, nil
	}
	if !offered || diskControllerType == "" {
		return offered, nil
	}
	sizes, err := FilterComputeSizesByDiskControllerType(
		ctx, &c.Location, []string{c.ComputeSize}, diskControllerType)
	if err != nil {
		return false, err
	}
	if len(sizes) == 0 {
		logging.Debugf("skipping %s in %s: it does not support disk controller type %s required by the image",
			c.ComputeSize, c.Location, diskControllerType)
	}
	return len(sizes) > 0, nil
}

func osType(os *string) string {
	if os == nil {
		return "linux"
	}
	switch *os {
	case "fedora", "RHEL", "rhel", "ubuntu":
		return "linux"
	case "windows", "Windows":
		return "windows"
	default:
		return ""
	}
}
