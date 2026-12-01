//go:build integration

package scheduler

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
)

// spCoverageGuard fails the completeness fixture on any Cost Explorer
// GetReservationCoverage call filtered on a Savings Plan service slug: daily
// usage history is not defined for plans, and each such call is billed.
type spCoverageGuard struct{ *completenessHTTP }

func (g spCoverageGuard) Do(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	if req.Header.Get("X-Amz-Target") == "AWSInsightsIndexService.GetReservationCoverage" &&
		bytes.Contains(raw, []byte("savings-plans-")) {
		g.unexpected.Add(1)
		return nil, fmt.Errorf("coverage call for a Savings Plan service: %s", raw)
	}
	return g.completenessHTTP.Do(req)
}
