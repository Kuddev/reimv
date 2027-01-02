package uiapi

// IOSWizardSpace is the free-space budget for bundled downloads only. The
// sparse guest capacity is not a host allocation. Keep the unmeasured fallback
// in sync with nativeios.checkSpace: only measured budgets are additive.
func IOSWizardSpace(model, version, build, cloudBuild string, sameVolume bool) (dataGiB, deviceGiB uint64) {
	if model != "iPhone17,3" || cloudBuild != "23E5207q" {
		return 60, 25
	}
	switch {
	case version == "26.6.2" && build == "23G90":
		dataGiB, deviceGiB = 27, 20
	case version == "27.0.1" && build == "24A446":
		dataGiB, deviceGiB = 31, 22
	default:
		return 60, 25
	}
	if sameVolume {
		dataGiB += deviceGiB
	}
	// The wizard's data-volume floor applies after combining allocations.
	return max(30, dataGiB), deviceGiB
}
