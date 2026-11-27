package remediate

// ActionMode defines safe file remediation operations.
type ActionMode string

const (
	ModeQuarantine ActionMode = "quarantine"
	ModeHardlink   ActionMode = "hardlink"
	ModeSymlink    ActionMode = "symlink"
	ModeDelete     ActionMode = "delete"
	ModeFixExt     ActionMode = "fix_extension"
	ModeHealBitRot ActionMode = "heal_bitrot"
)

// Plan describes a validated remediation batch respecting Protected Paths.
type Plan struct {
	Mode        ActionMode `json:"mode"`
	TargetPaths []string   `json:"target_paths"`
	DryRun      bool       `json:"dry_run"`
}
