package api

import (
	"fmt"
	"strings"
	"time"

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
// aggregated count exceeds the stored recommendation's count (tolerance 0),
// unless a non-stale request carries the exact server-computed override phrase.
func enforceRecommendedQuantities(session *Session, recs []config.RecommendationRecord, recKeys []string, byKey map[string]config.RecommendationRecord, quantityOverrideConfirmation string) (*config.QuantityOverride, error) {
	groups := aggregateRequestedQuantities(recs, recKeys, byKey)
	offending, keys, totalRequested, totalRecommended, stale := collectOffendingQuantities(groups)
	if len(offending) == 0 {
		return nil, nil
	}
	if !stale && common.CheckQuantityOverride(quantityOverrideConfirmation, totalRequested, totalRecommended) {
		return recordQuantityOverride(session, offending, keys, quantityOverrideConfirmation), nil
	}
	return nil, buildQuantityRefusalError(session, offending, keys, totalRequested, totalRecommended, stale)
}

func recordQuantityOverride(session *Session, offending []overRecommendedItem, keys []string, confirmation string) *config.QuantityOverride {
	items := make([]config.QuantityOverrideItem, len(offending))
	for i, o := range offending {
		items[i] = config.QuantityOverrideItem{
			Key:         keys[i],
			Description: o.Description,
			Recommended: o.Recommended,
			Requested:   o.Requested,
		}
	}
	return &config.QuantityOverride{
		OverriddenAt: time.Now().UTC(),
		OverriddenBy: quantityOverrideActor(session),
		Phrase:       strings.TrimSpace(confirmation),
		Items:        items,
	}
}

// logQuantityOverrideAccepted emits the purchase_quantity_override audit log
// only after the execution has been persisted and was not collapsed as an
// idempotent duplicate.
func logQuantityOverrideAccepted(session *Session, override *config.QuantityOverride) {
	if override == nil {
		return
	}
	keys := make([]string, len(override.Items))
	var totalRequested, totalRecommended int
	for i, item := range override.Items {
		keys[i] = item.Key
		totalRequested += item.Requested
		totalRecommended += item.Recommended
	}
	logging.Infof("purchase_quantity_override user=%s keys=%v requested=%d recommended=%d",
		quantityLogUser(session), keys, totalRequested, totalRecommended)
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

func quantityOverrideActor(session *Session) string {
	if session == nil {
		return "unknown"
	}
	if actor := fourEyesActorIdentity(session); actor != "" {
		return actor
	}
	return "unknown"
}
