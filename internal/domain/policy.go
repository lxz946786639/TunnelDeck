package domain

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strings"
)

// RouteCoverageStatus describes how a requested business route relates to the
// frozen routing policy. A fixed VPN tunnel address is never part of this
// comparison; only requested route CIDRs are.
type RouteCoverageStatus string

const (
	RouteCoverageCovered   RouteCoverageStatus = "covered"
	RouteCoveragePartial   RouteCoverageStatus = "partial"
	RouteCoverageUncovered RouteCoverageStatus = "uncovered"
	RouteCoverageInvalid   RouteCoverageStatus = "invalid"
)

type RouteCoverageItem struct {
	CIDR   string              `json:"cidr"`
	Status RouteCoverageStatus `json:"status"`
}

type RouteCoverage struct {
	Status RouteCoverageStatus `json:"status"`
	Items  []RouteCoverageItem `json:"items"`
}

// NormalizeRequestedRoutes validates user-requested business routes with the
// same rules as split-tunnel policy routes: IPv4 CIDR, allowlist, VPN conflict,
// duplicates and overlap. An empty allowedRoutes list means unrestricted.
func NormalizeRequestedRoutes(requested []string, allowedRoutes []netip.Prefix, vpn netip.Prefix) ([]string, error) {
	policy := RoutingPolicy{Mode: PolicySplitTunnel, RouteCIDRs: requested, Schema: 1}
	normalized, err := policy.Normalize(allowedRoutes, nil, vpn)
	if err != nil {
		return nil, err
	}
	return normalized.RouteCIDRs, nil
}

type prefixRange struct {
	start uint32
	end   uint32
}

func ipv4PrefixRange(raw string) (prefixRange, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() <= 0 {
		return prefixRange{}, errors.New("invalid IPv4 prefix")
	}
	addr := prefix.Masked().Addr().As4()
	start := uint32(addr[0])<<24 | uint32(addr[1])<<16 | uint32(addr[2])<<8 | uint32(addr[3])
	return prefixRange{start: start, end: start + (uint32(1) << (32 - prefix.Bits()))}, nil
}

// mergedRanges returns the union of overlapping or adjacent IPv4 intervals.
// Several smaller policy routes can together fully cover one requested route.
func mergedRanges(ranges []prefixRange) []prefixRange {
	slices.SortFunc(ranges, func(a, b prefixRange) int { return cmp.Compare(a.start, b.start) })
	merged := make([]prefixRange, 0, len(ranges))
	for _, candidate := range ranges {
		if len(merged) == 0 || candidate.start > merged[len(merged)-1].end {
			merged = append(merged, candidate)
			continue
		}
		if candidate.end > merged[len(merged)-1].end {
			merged[len(merged)-1].end = candidate.end
		}
	}
	return merged
}

// CompareRequestedRoutes compares the original applicant routes against the
// final policy. Full tunnel covers every valid IPv4 request. Split tunnel must
// contain each requested prefix; a partial overlap is reported separately.
func CompareRequestedRoutes(requested []string, policy RoutingPolicy) RouteCoverage {
	result := RouteCoverage{Status: RouteCoverageCovered, Items: make([]RouteCoverageItem, 0, len(requested))}
	if len(requested) == 0 {
		return result
	}
	policyRanges := make([]prefixRange, 0, len(policy.RouteCIDRs))
	if policy.Mode == PolicySplitTunnel {
		for _, raw := range policy.RouteCIDRs {
			parsed, err := ipv4PrefixRange(raw)
			if err != nil {
				result.Status = RouteCoverageInvalid
				continue
			}
			policyRanges = append(policyRanges, parsed)
		}
		policyRanges = mergedRanges(policyRanges)
	}
	for _, raw := range requested {
		item := RouteCoverageItem{CIDR: strings.TrimSpace(raw), Status: RouteCoverageInvalid}
		target, err := ipv4PrefixRange(raw)
		if err == nil {
			switch {
			case policy.Mode == PolicyFullTunnel:
				item.Status = RouteCoverageCovered
			case policy.Mode != PolicySplitTunnel:
				item.Status = RouteCoverageInvalid
			default:
				covered := uint32(0)
				overlap := uint32(0)
				for _, candidate := range policyRanges {
					if candidate.start <= target.start && target.end <= candidate.end {
						item.Status = RouteCoverageCovered
						break
					}
					start := max(candidate.start, target.start)
					end := min(candidate.end, target.end)
					if start < end {
						overlap += end - start
						covered = overlap
					}
				}
				if item.Status != RouteCoverageCovered {
					switch {
					case overlap == 0:
						item.Status = RouteCoverageUncovered
					case covered == target.end-target.start:
						item.Status = RouteCoverageCovered
					default:
						item.Status = RouteCoveragePartial
					}
				}
			}
		}
		result.Items = append(result.Items, item)
		// A single serious gap must never be downgraded by a later, milder
		// result. Keep the aggregate at the strictest observed status.
		if item.Status == RouteCoverageInvalid || result.Status == RouteCoverageInvalid {
			result.Status = RouteCoverageInvalid
		} else if item.Status == RouteCoverageUncovered || result.Status == RouteCoverageUncovered {
			result.Status = RouteCoverageUncovered
		} else if item.Status == RouteCoveragePartial {
			result.Status = RouteCoveragePartial
		}
	}
	return result
}

// RouteCoverageRequiresReview reports whether approval must resolve the gap.
func RouteCoverageRequiresReview(status RouteCoverageStatus) bool {
	return status == RouteCoveragePartial || status == RouteCoverageUncovered || status == RouteCoverageInvalid
}
