//go:build drivetoolkit

package main

// Drive Toolkit's releases stand in its own repository, under tags v<version>.
const (
	applicationID        = "Drive-Toolkit"
	stableExecutableName = "Drive-Toolkit.exe"
	updateFeedURL        = ""
	binaryIdentityPrefix = "SICM_BINARY_ID|Drive-Toolkit|"
	updateProductName    = "Drive Toolkit"
	updateDataFolder     = "Drive Toolkit"
	repositoryName       = "Drive-Toolkit"
	releaseTagPrefix     = "v"
	updateTagsURL        = "https://api.github.com/repos/TechSavageWorks/Drive-Toolkit/git/matching-refs/tags/v"
)
