package tool

import (
	"sort"
	"strings"
	"unicode"
)

// suggestVisibleTools 为拼错/过期的工具名返回当前角色确实可用的相近名称。
// 比较时剥离 MCP 插件前缀，避免 host_computer_use__ 等长前缀淹没真正的名称差异。
func (r *Registry) suggestVisibleTools(input, roleID string) []string {
	r.mu.RLock()
	candidates := make([]string, 0, len(r.tools))
	for name := range r.tools {
		candidates = append(candidates, name)
	}
	r.mu.RUnlock()

	visible := candidates[:0]
	for _, name := range candidates {
		if r.pluginVisibility != nil {
			owned, allowed := r.pluginVisibility(roleID, name)
			if owned && !allowed {
				continue
			}
		}
		visible = append(visible, name)
	}
	return nearestToolNames(input, visible, 3)
}

type toolNameDistance struct {
	name     string
	distance int
}

func nearestToolNames(input string, candidates []string, limit int) []string {
	if limit <= 0 {
		return nil
	}
	normalizedInput := normalizeToolNameForMatch(BareToolName(input))
	if normalizedInput == "" {
		return nil
	}
	matches := make([]toolNameDistance, 0, len(candidates))
	for _, candidate := range candidates {
		normalizedCandidate := normalizeToolNameForMatch(BareToolName(candidate))
		if normalizedCandidate == "" || normalizedCandidate == normalizedInput {
			continue
		}
		distance := levenshteinDistance(normalizedInput, normalizedCandidate)
		threshold := max(2, max(len([]rune(normalizedInput)), len([]rune(normalizedCandidate)))/2)
		prefixMatch := len([]rune(normalizedCandidate)) >= 3 &&
			(strings.HasPrefix(normalizedInput, normalizedCandidate) || strings.HasPrefix(normalizedCandidate, normalizedInput))
		if distance > threshold && !prefixMatch {
			continue
		}
		matches = append(matches, toolNameDistance{name: candidate, distance: distance})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].distance != matches[j].distance {
			return matches[i].distance < matches[j].distance
		}
		return matches[i].name < matches[j].name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.name)
	}
	return out
}

func normalizeToolNameForMatch(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

func levenshteinDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	previous := make([]int, len(br)+1)
	for j := range previous {
		previous[j] = j
	}
	for i, ra := range ar {
		current := make([]int, len(br)+1)
		current[0] = i + 1
		for j, rb := range br {
			cost := 0
			if ra != rb {
				cost = 1
			}
			current[j+1] = min(current[j]+1, previous[j+1]+1, previous[j]+cost)
		}
		previous = current
	}
	return previous[len(br)]
}
