package skills

import (
	"os"
	"path/filepath"
	"strings"
)

// LoadPackSkillDirs returns skill directories inside installed packs while rejecting
// symlinked pack directories or symlinked <pack>/skills directories that escape packsDir.
func LoadPackSkillDirs(packsDir string) []string {
	realPacksDir, err := filepath.EvalSymlinks(packsDir)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(realPacksDir)
	if err != nil {
		return nil
	}

	var packDirs []string
	prefix := realPacksDir + string(filepath.Separator)
	for _, e := range entries {
		packPath := filepath.Join(realPacksDir, e.Name())
		pInfo, err := os.Lstat(packPath)
		if err != nil || pInfo.Mode()&os.ModeSymlink != 0 || !pInfo.IsDir() {
			continue
		}
		skillDir := filepath.Join(packPath, "skills")
		sInfo, err := os.Lstat(skillDir)
		if err != nil || sInfo.Mode()&os.ModeSymlink != 0 || !sInfo.IsDir() {
			continue
		}
		realSkillDir, err := filepath.EvalSymlinks(skillDir)
		if err != nil || !strings.HasPrefix(realSkillDir, prefix) {
			continue
		}
		packDirs = append(packDirs, realSkillDir)
	}
	return packDirs
}
