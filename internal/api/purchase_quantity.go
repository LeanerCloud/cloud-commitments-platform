package api

import (
	"fmt"
	"strings"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

const (
	errCodeQuantityAboveRecommended = "QUANTITY_ABOVE_RECOMMENDED"
	errCodeRecommendationChanged    = "RECOMMENDATION_CHANGED"
)

type overRecommendedItem struct {
	Description string `json:"description"`
	Index       int    `json:"index"`
	Recommended int    `json:"recommended"`
	Requested   int    `json:"requested"`
}

type quantityGroup struct {
	key            string
	description    string
	firstIndex     int
	recommended    int
	requested      int
	maxRecommended int
}

// enforceRecommendedQuantities aggregates requested counts across non-Savings-Plan
// recommendations sharing a stored identity key and refuses any batch where an
// aggregated count exceeds the stored recommendation's count (tolerance 0).
//
//nolint:unparam // quantityOverrideConfirmation is threaded here and verified in P2.
func enforceRecommendedQuantities(session *Session, recs []config.RecommendationRecord, recKeys []string, byKey map[string]config.RecommendationRecord, quantityOverrideConfirmation string) error {
	_ = quantityOverrideConfirmation
	groups := aggregateRequestedQuantities(recs, recKeys, byKey)
	offending, keys, totalRequested, totalRecommended, stale := collectOffendingQuantities(groups)
	if len(offending) == 0 {
		return nil
	}
	return buildQuantityRefusalError(session, offending, keys, totalRequested, totalRecommended, stale)
}

func aggregateRequestedQuantities(recs []config.RecommendationRecord, recKeys []string, byKey map[string]config.RecommendationRecord) []*quantityGroup {
	groupsByKey := make(map[string]*quantityGroup, len(recs))
	ordered := make([]*quantityGroup, 0, len(recs))
	for i := range recs {
		rec := &recs[i]
		if common.IsSavingsPlan(common.ServiceType(rec.Service)) || isSavingsPlanSlug(rec.Service) {
			continue
		}
		key := recKeys[i]
		stored := byKey[key]
		g, exists := groupsByKey[key]
		if !exists {
			g = &quantityGroup{
				key:         strings.ReplaceAll(key, "\x1f", "|"),
				description: describeRec(&stored),
				firstIndex:  i,
				recommended: stored.Count,
			}
			groupsByKey[key] = g
			ordered = append(ordered, g)
		}
		g.requested += rec.Count
		if rec.RecommendedCount > g.maxRecommended {
			g.maxRecommended = rec.RecommendedCount
		}
	}
	return ordered
}

func collectOffendingQuantities(groups []*quantityGroup) (offending []overRecommendedItem, keys []string, totalRequested, totalRecommended int, stale bool) {
	for _, g := range groups {
		if g.requested <= g.recommended {
			continue
		}
		offending = append(offending, overRecommendedItem{
			Index:       g.firstIndex,
			Description: g.description,
			Recommended: g.recommended,
			Requested:   g.requested,
		})
		keys = append(keys, g.key)
		totalRequested += g.requested
		totalRecommended += g.recommended
		if g.maxRecommended >= g.requested {
			stale = true
		}
	}
	return offending, keys, totalRequested, totalRecommended, stale
}

func buildQuantityRefusalError(session *Session, offending []overRecommendedItem, keys []string, totalRequested, totalRecommended int, stale bool) error {
	user := quantityLogUser(session)
	if stale {
		logging.Warnf("purchase_quantity_refused user=%s keys=%v requested=%d recommended=%d code=%s",
			user, keys, totalRequested, totalRecommended, errCodeRecommendationChanged)
		return NewClientErrorWithDetails(422, "recommendations changed, refresh and review", map[string]any{
			"code":             errCodeRecommendationChanged,
			"over_recommended": offending,
		})
	}
	phrase := common.QuantityOverridePhrase(totalRequested, totalRecommended)
	logging.Warnf("purchase_quantity_refused user=%s keys=%v requested=%d recommended=%d code=%s",
		user, keys, totalRequested, totalRecommended, errCodeQuantityAboveRecommended)
	return NewClientErrorWithDetails(422,
		fmt.Sprintf("requested quantity (%d) exceeds recommended quantity (%d); confirm with %q to override", totalRequested, totalRecommended, phrase),
		map[string]any{
			"code":                  errCodeQuantityAboveRecommended,
			"over_recommended":      offending,
			"required_confirmation": phrase,
		},
	)
}

func quantityLogUser(session *Session) string {
	if session != nil && session.UserID != "" {
		return session.UserID
	}
	return "unknown"
}
