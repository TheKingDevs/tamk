package entity

type UpdateLevel int

const (
	UpdateLevelOptional UpdateLevel = 0
	UpdateLevelPatch    UpdateLevel = 1
	UpdateLevelMinor    UpdateLevel = 2
	UpdateLevelMajor    UpdateLevel = 3
	UpdateLevelCritical UpdateLevel = 4
)

type UpdateInfo struct {
	CurrentVersion string
	LatestVersion  string
	Level          UpdateLevel
	ReleaseNotes   string
	DownloadURL    string
	// ChecksumURL is the SHA256SUMS.txt asset of the same release,
	// when the release publishes one.
	ChecksumURL string
	ReleaseDate string
	// PrereleaseOnly marks the honest no-target answer for a
	// stable-channel build when the only newer release is an
	// experimental prerelease: LatestVersion names it so the
	// command can say it exists for manual download, but it
	// is never installable by `tamk update` and carries no
	// download URL.
	PrereleaseOnly bool
}
