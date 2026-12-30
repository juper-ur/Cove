// Package update 实现基于 GitHub Releases 的 Windows 安装包自动更新。
// 更新只使用 NSIS 安装包（不依赖便携版 exe），并通过 SHA256SUMS 校验完整性。
package update

import (
	"strconv"
	"strings"
)

// Version 是当前应用版本号；发版时需与 build/config.yml 中的 info.version 保持一致。
var Version = "0.1.0"

// NormalizeVersion 去掉版本号前缀 v/V 以及构建元数据（+ 之后的内容）。
func NormalizeVersion(version string) string {
	v := strings.TrimSpace(version)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	return v
}

// IsNewerVersion 判断 latest 是否比 current 更新。
func IsNewerVersion(latest, current string) bool {
	return compareVersions(latest, current) > 0
}

// compareVersions 按 semver 规则比较版本号：先比较主/次/修订号，再比较预发布标识。
func compareVersions(a, b string) int {
	coreA, preA := splitPrerelease(NormalizeVersion(a))
	coreB, preB := splitPrerelease(NormalizeVersion(b))
	if cmp := compareCore(coreA, coreB); cmp != 0 {
		return cmp
	}
	return comparePrerelease(preA, preB)
}

func splitPrerelease(version string) (core, prerelease string) {
	if idx := strings.IndexByte(version, '-'); idx >= 0 {
		return version[:idx], version[idx+1:]
	}
	return version, ""
}

func compareCore(a, b string) int {
	partsA := strings.Split(a, ".")
	partsB := strings.Split(b, ".")
	count := max(len(partsA), len(partsB))
	for i := range count {
		numA := parseVersionPart(partsA, i)
		numB := parseVersionPart(partsB, i)
		if numA == numB {
			continue
		}
		if numA < numB {
			return -1
		}
		return 1
	}
	return 0
}

func parseVersionPart(parts []string, index int) int {
	if index >= len(parts) {
		return 0
	}
	value, err := strconv.Atoi(strings.TrimSpace(parts[index]))
	if err != nil || value < 0 {
		return 0
	}
	return value
}

func comparePrerelease(a, b string) int {
	// 无预发布标识的正式版本高于同号的预发布版本。
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	idsA := strings.Split(a, ".")
	idsB := strings.Split(b, ".")
	count := min(len(idsA), len(idsB))
	for i := range count {
		if cmp := comparePrereleaseID(idsA[i], idsB[i]); cmp != 0 {
			return cmp
		}
	}
	switch {
	case len(idsA) == len(idsB):
		return 0
	case len(idsA) < len(idsB):
		return -1
	default:
		return 1
	}
}

func comparePrereleaseID(a, b string) int {
	numA, errA := strconv.Atoi(a)
	numB, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		switch {
		case numA < numB:
			return -1
		case numA > numB:
			return 1
		default:
			return 0
		}
	case errA == nil:
		// 数字标识在 semver 中优先级低于字母标识。
		return -1
	case errB == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}
