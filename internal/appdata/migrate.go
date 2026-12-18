package appdata

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxLegacyConfigBytes = 2 << 20
	maxLegacyRuleBytes   = 128 << 10
	legacyConfigName     = "config.yaml"
	legacyRulesName      = "rules"
)

var (
	errLegacySourceChanged = errors.New("legacy source changed after confirmation")
	errLegacyTargetChanged = errors.New("legacy target changed after confirmation")
	errLegacyTargetExists  = errors.New("legacy target appeared concurrently")
	errLegacyUnsupported   = errors.New("legacy entry is not a regular file")
	errLegacyTooLarge      = errors.New("legacy entry exceeds size limit")
)

// legacyMigrationEvent 是一条迁移诊断记录。它只携带路径、大小与原因文本，
// 绝不包含文件内容。
type legacyMigrationEvent struct {
	Kind   string
	Name   string
	Target string
	Size   int64
	Detail string
}

// legacyMigrationSink 接收迁移诊断，默认输出单行无内容日志。
var legacyMigrationSink = func(event legacyMigrationEvent) {
	log.Printf("legacy assistant home migration: kind=%s name=%q target=%q size=%d detail=%q",
		event.Kind, event.Name, event.Target, event.Size, event.Detail)
}

func reportLegacyEvent(kind string, name string, target string, size int64, err error) {
	detail := ""
	if err != nil {
		detail = err.Error()
	}
	legacyMigrationSink(legacyMigrationEvent{Kind: kind, Name: name, Target: target, Size: size, Detail: detail})
}

// confirmedLegacyFile 记录一次已确证的文件迁移，供清理阶段逐源复核。
type confirmedLegacyFile struct {
	name   string // 相对旧根
	target string // 相对新根
	size   int64
	info   os.FileInfo
	digest [sha256.Size]byte
}

func ensureAssistantHome() error {
	migrateLegacyAssistantHome()
	for _, path := range PrivateDirPaths() {
		if err := ensurePrivateDir(path); err != nil {
			return fmt.Errorf("secure assistant directory: %w", err)
		}
	}
	return nil
}

func EnsureAssistantHome() error {
	return ensureAssistantHome()
}

// migrateLegacyAssistantHome 把旧版根下的配置与规则复制到新根。
// 每个已确证的源文件独立收尾：清理前重新校验源身份、源字节与目标字节，
// 任一项不成立就保留源文件。未确证条目（未知文件、历史、嵌套目录、
// 链接根、冲突源）一律保留，删除只使用非递归 Remove，且限定在
// os.Root 打开的目标/旧路径内。
func migrateLegacyAssistantHome() {
	legacyRootPath := legacyRootDir()
	if legacyRootPath == "" || samePath(legacyRootPath, RootDir()) {
		return
	}
	rootInfo, err := os.Lstat(legacyRootPath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		reportLegacyEvent("legacy-root-rejected", "", "", fileSize(rootInfo), err)
		return
	}
	legacyRoot, err := os.OpenRoot(legacyRootPath)
	if err != nil {
		reportLegacyEvent("legacy-root-unreadable", "", "", rootInfo.Size(), err)
		return
	}
	defer legacyRoot.Close()

	entries, err := fs.ReadDir(legacyRoot.FS(), ".")
	if err != nil {
		reportLegacyEvent("legacy-root-unreadable", "", "", rootInfo.Size(), err)
		return
	}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.Name()] = true
	}

	var target *os.Root
	if present[legacyConfigName] || present[legacyRulesName] {
		target, err = openLegacyTargetRoot()
		if err != nil {
			// 无法取得目标根时不复制也不删除。
			reportLegacyEvent("target-root-unavailable", "", "", 0, err)
			return
		}
		defer target.Close()
	}

	unresolved := false
	confirmed := make([]confirmedLegacyFile, 0, 2)

	if present[legacyConfigName] {
		file, complete := migrateLegacyFileEntry(legacyRoot, legacyConfigName, target, legacyConfigName, maxLegacyConfigBytes)
		if file != nil {
			confirmed = append(confirmed, *file)
		}
		if !complete {
			unresolved = true
		}
	}

	rulesComplete := true
	var rulesInfo os.FileInfo
	if present[legacyRulesName] {
		var rulesFiles []confirmedLegacyFile
		rulesFiles, rulesComplete, rulesInfo = migrateLegacyRulesDir(legacyRoot)
		confirmed = append(confirmed, rulesFiles...)
		if !rulesComplete {
			unresolved = true
		}
	}

	for _, entry := range entries {
		name := entry.Name()
		if name == legacyConfigName || name == legacyRulesName {
			continue
		}
		// 未知条目（含历史与嵌套目录）永远保留，但不阻止已确证文件收尾。
		unresolved = true
		size := int64(0)
		if info, infoErr := entry.Info(); infoErr == nil {
			size = info.Size()
		}
		reportLegacyEvent("legacy-entry-preserved", name, "", size, nil)
	}

	for _, file := range confirmed {
		if err := finalizeLegacyFile(legacyRoot, target, file); err != nil {
			reportLegacyEvent("legacy-file-retained", file.name, file.target, file.size, err)
			unresolved = true
			continue
		}
		reportLegacyEvent("legacy-file-removed", file.name, file.target, file.size, nil)
	}

	if present[legacyRulesName] && rulesComplete {
		if err := finalizeLegacyDir(legacyRoot, legacyRulesName, rulesInfo); err != nil {
			reportLegacyEvent("legacy-dir-retained", legacyRulesName, "", 0, err)
			unresolved = true
		} else {
			reportLegacyEvent("legacy-dir-removed", legacyRulesName, "", 0, nil)
		}
	}

	if !unresolved {
		finalizeLegacyRoot(legacyRoot, legacyRootPath, rootInfo)
	}
}

func openLegacyTargetRoot() (*os.Root, error) {
	if err := ensurePrivateDir(RootDir()); err != nil {
		return nil, fmt.Errorf("prepare assistant root: %w", err)
	}
	root, err := os.OpenRoot(RootDir())
	if err != nil {
		return nil, fmt.Errorf("open assistant root: %w", err)
	}
	return root, nil
}

// migrateLegacyRulesDir 复制旧版 rules 目录的直接子文件。
// 返回已确证文件、是否全部确证，以及扫描时的目录身份。
func migrateLegacyRulesDir(legacyRoot *os.Root) ([]confirmedLegacyFile, bool, os.FileInfo) {
	info, err := legacyRoot.Lstat(legacyRulesName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		reportLegacyEvent("rules-rejected", legacyRulesName, "", fileSize(info), err)
		return nil, false, nil
	}
	if err := ensurePrivateDir(RulesRootPath()); err != nil {
		reportLegacyEvent("rules-target-unavailable", legacyRulesName, legacyRulesName, 0, err)
		return nil, false, info
	}
	sourceRoot, err := legacyRoot.OpenRoot(legacyRulesName)
	if err != nil {
		reportLegacyEvent("rules-rejected", legacyRulesName, "", info.Size(), err)
		return nil, false, info
	}
	defer sourceRoot.Close()
	// 以绝对路径打开目标 rules 根：Go 1.25 在 Windows 上对
	// Root.OpenRoot("rules") 返回相对 Name()，会导致后续临时文件路径落到进程工作目录。
	targetRulesRoot, err := os.OpenRoot(RulesRootPath())
	if err != nil {
		reportLegacyEvent("rules-target-unavailable", legacyRulesName, legacyRulesName, 0, err)
		return nil, false, info
	}
	defer targetRulesRoot.Close()

	entries, err := fs.ReadDir(sourceRoot.FS(), ".")
	if err != nil {
		reportLegacyEvent("rules-rejected", legacyRulesName, "", info.Size(), err)
		return nil, false, info
	}
	confirmed := make([]confirmedLegacyFile, 0, len(entries))
	complete := true
	for _, entry := range entries {
		name := entry.Name()
		displayName := filepath.Join(legacyRulesName, name)
		if !canonicalLegacyChildName(name) {
			complete = false
			reportLegacyEvent("rules-child-rejected", displayName, "", 0, nil)
			continue
		}
		file, childComplete := migrateLegacyFileEntry(sourceRoot, name, targetRulesRoot, name, maxLegacyRuleBytes)
		if file != nil {
			file.name = displayName
			file.target = displayName
			confirmed = append(confirmed, *file)
		}
		if !childComplete {
			complete = false
		}
	}
	return confirmed, complete, info
}

func canonicalLegacyChildName(name string) bool {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

// migrateLegacyFileEntry 把单个旧版文件复制到目标位置。
// 目标已存在且字节一致时视为已确证；内容不一致时视为冲突并保留旧文件。
func migrateLegacyFileEntry(legacyRoot *os.Root, sourceName string, targetRoot *os.Root, targetName string, maxBytes int64) (*confirmedLegacyFile, bool) {
	sourceInfo, err := legacyRoot.Lstat(sourceName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil || !sourceInfo.Mode().IsRegular() || sourceInfo.Mode()&os.ModeSymlink != 0 || sourceInfo.Size() > maxBytes {
		reportLegacyEvent("legacy-source-rejected", sourceName, targetName, fileSize(sourceInfo), err)
		return nil, false
	}
	sourceDigest, sourceSize, err := digestLegacyFile(legacyRoot, sourceName, maxBytes)
	if err != nil {
		reportLegacyEvent("legacy-source-unreadable", sourceName, targetName, sourceInfo.Size(), err)
		return nil, false
	}

	if targetInfo, targetErr := targetRoot.Lstat(targetName); targetErr == nil {
		if !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 {
			reportLegacyEvent("legacy-target-rejected", sourceName, targetName, fileSize(targetInfo), nil)
			return nil, false
		}
		if err := ensurePrivateFile(filepath.Join(targetRoot.Name(), targetName)); err != nil {
			reportLegacyEvent("legacy-target-unavailable", sourceName, targetName, fileSize(targetInfo), err)
			return nil, false
		}
		targetDigest, targetSize, digestErr := digestLegacyFile(targetRoot, targetName, maxBytes)
		if digestErr != nil {
			reportLegacyEvent("legacy-target-unreadable", sourceName, targetName, fileSize(targetInfo), digestErr)
			return nil, false
		}
		if targetSize != sourceSize || targetDigest != sourceDigest {
			// 冲突源：目标已有不同内容，旧文件必须保留。
			reportLegacyEvent("legacy-conflict", sourceName, targetName, sourceSize, nil)
			return nil, false
		}
		return &confirmedLegacyFile{name: sourceName, target: targetName, size: sourceSize, info: sourceInfo, digest: sourceDigest}, true
	} else if !errors.Is(targetErr, os.ErrNotExist) {
		reportLegacyEvent("legacy-target-unavailable", sourceName, targetName, 0, targetErr)
		return nil, false
	}

	if err := copyLegacyFileRooted(legacyRoot, sourceName, targetRoot, targetName, maxBytes); err != nil {
		if errors.Is(err, errLegacyTargetExists) {
			// 复制期间出现的目标：只有字节完全一致才算确证，绝不覆盖。
			targetDigest, targetSize, digestErr := digestLegacyFile(targetRoot, targetName, maxBytes)
			if digestErr == nil && targetSize == sourceSize && targetDigest == sourceDigest {
				return &confirmedLegacyFile{name: sourceName, target: targetName, size: sourceSize, info: sourceInfo, digest: sourceDigest}, true
			}
			reportLegacyEvent("legacy-conflict", sourceName, targetName, sourceSize, err)
			return nil, false
		}
		reportLegacyEvent("legacy-copy-failed", sourceName, targetName, sourceSize, err)
		return nil, false
	}
	return &confirmedLegacyFile{name: sourceName, target: targetName, size: sourceSize, info: sourceInfo, digest: sourceDigest}, true
}

// finalizeLegacyFile 在删除旧文件前重新校验来源身份、来源字节与目标字节。
func finalizeLegacyFile(legacyRoot *os.Root, targetRoot *os.Root, file confirmedLegacyFile) error {
	current, err := legacyRoot.Lstat(file.name)
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || current.Mode()&os.ModeSymlink != 0 ||
		!os.SameFile(file.info, current) || current.Size() != file.size {
		return errLegacySourceChanged
	}
	sourceDigest, sourceSize, err := digestLegacyFile(legacyRoot, file.name, file.size)
	if err != nil {
		return errLegacySourceChanged
	}
	if sourceSize != file.size || sourceDigest != file.digest {
		return errLegacySourceChanged
	}
	targetInfo, err := targetRoot.Lstat(file.target)
	if err != nil {
		return err
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 {
		return errLegacyTargetChanged
	}
	targetDigest, targetSize, err := digestLegacyFile(targetRoot, file.target, file.size)
	if err != nil {
		return errLegacyTargetChanged
	}
	if targetSize != file.size || targetDigest != file.digest {
		return errLegacyTargetChanged
	}
	return legacyRoot.Remove(file.name)
}

// finalizeLegacyDir 只以非递归方式移除已确证且已清空的目录。
func finalizeLegacyDir(legacyRoot *os.Root, name string, expected os.FileInfo) error {
	info, err := legacyRoot.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(expected, info) {
		return errLegacySourceChanged
	}
	dir, err := legacyRoot.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("legacy directory still holds unconfirmed entries")
	}
	return legacyRoot.Remove(name)
}

// finalizeLegacyRoot 只在旧根已空时，通过父目录 os.Root 非递归移除该目录项。
func finalizeLegacyRoot(legacyRoot *os.Root, legacyRootPath string, expected os.FileInfo) {
	entries, err := fs.ReadDir(legacyRoot.FS(), ".")
	if err != nil || len(entries) != 0 {
		reportLegacyEvent("legacy-root-retained", filepath.Base(legacyRootPath), "", 0, err)
		return
	}
	// Windows 不允许删除仍被打开的目录句柄，移除前先释放旧根。
	if err := legacyRoot.Close(); err != nil {
		reportLegacyEvent("legacy-root-retained", filepath.Base(legacyRootPath), "", 0, err)
		return
	}
	parent, err := os.OpenRoot(filepath.Dir(legacyRootPath))
	if err != nil {
		reportLegacyEvent("legacy-root-retained", filepath.Base(legacyRootPath), "", 0, err)
		return
	}
	defer parent.Close()
	base := filepath.Base(legacyRootPath)
	current, err := parent.Lstat(base)
	if err != nil || !current.IsDir() || current.Mode()&os.ModeSymlink != 0 || !os.SameFile(expected, current) {
		reportLegacyEvent("legacy-root-retained", base, "", 0, errLegacySourceChanged)
		return
	}
	if err := parent.Remove(base); err != nil {
		reportLegacyEvent("legacy-root-retained", base, "", 0, err)
		return
	}
	reportLegacyEvent("legacy-root-removed", base, "", 0, nil)
}

func digestLegacyFile(root *os.Root, name string, maxBytes int64) ([sha256.Size]byte, int64, error) {
	var sum [sha256.Size]byte
	file, err := root.Open(name)
	if err != nil {
		return sum, 0, err
	}
	defer file.Close()
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, maxBytes+1))
	if err != nil {
		return sum, 0, err
	}
	if written > maxBytes {
		return sum, 0, errLegacyTooLarge
	}
	copy(sum[:], hash.Sum(nil))
	return sum, written, nil
}

// copyLegacyFile 把旧文件以私有权限复制到尚不存在的目标路径，
// 并用硬链接完成原子放置：并发出现的目标不会被覆盖。
func copyLegacyFile(sourcePath string, targetPath string, maxBytes int64) bool {
	info, err := os.Lstat(sourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return false
	}
	targetDir := filepath.Dir(targetPath)
	if err := ensurePrivateDir(targetDir); err != nil {
		return false
	}
	targetRoot, err := os.OpenRoot(targetDir)
	if err != nil {
		return false
	}
	defer targetRoot.Close()
	targetName := filepath.Base(targetPath)
	if _, err := targetRoot.Lstat(targetName); err == nil {
		return false // 目标已存在：交给确证逻辑，绝不覆盖。
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	sourceFile, err := os.Open(sourcePath)
	if err != nil {
		return false
	}
	defer sourceFile.Close()
	return placeLegacyFile(targetRoot, targetName, sourceFile, maxBytes) == nil
}

func copyLegacyFileRooted(sourceRoot *os.Root, sourceName string, targetRoot *os.Root, targetName string, maxBytes int64) error {
	sourceFile, err := sourceRoot.Open(sourceName)
	if err != nil {
		return err
	}
	defer sourceFile.Close()
	info, err := sourceFile.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errLegacyUnsupported
	}
	if info.Size() > maxBytes {
		return errLegacyTooLarge
	}
	return placeLegacyFile(targetRoot, targetName, sourceFile, maxBytes)
}

// placeLegacyFile 在目标目录内写临时文件，并以 Link（而非 Rename）原子放置，
// 因此并发创建的目标不会被覆盖；保持既有的 fsync 与目录同步语义。
func placeLegacyFile(targetRoot *os.Root, targetName string, sourceFile *os.File, maxBytes int64) error {
	dir := filepath.Dir(targetName)
	tempName, tempFile, err := createLegacyTempFile(targetRoot, dir)
	if err != nil {
		return err
	}
	tempPath := filepath.Join(targetRoot.Name(), tempName)
	placed := false
	defer func() {
		if !placed {
			_ = tempFile.Close()
			_ = targetRoot.Remove(tempName)
		}
	}()
	if err := tempFile.Chmod(0o600); err != nil {
		return err
	}
	if err := ensurePrivateFile(tempPath); err != nil {
		return err
	}
	written, err := io.Copy(tempFile, io.LimitReader(sourceFile, maxBytes+1))
	if err != nil {
		return err
	}
	if written > maxBytes {
		return errLegacyTooLarge
	}
	if err := tempFile.Sync(); err != nil {
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	if err := targetRoot.Link(tempName, targetName); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errLegacyTargetExists
		}
		return err
	}
	placed = true
	if err := targetRoot.Remove(tempName); err != nil {
		return err
	}
	return syncPrivateDir(filepath.Join(targetRoot.Name(), dir))
}

func createLegacyTempFile(root *os.Root, dir string) (string, *os.File, error) {
	for attempt := 0; attempt < 16; attempt++ {
		base := fmt.Sprintf(".migrate-%d-%d.tmp", os.Getpid(), time.Now().UnixNano()+int64(attempt))
		name := base
		if dir != "." && dir != "" {
			name = filepath.Join(dir, base)
		}
		file, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return name, file, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("create legacy temp file: no unique name")
}

func samePath(left string, right string) bool {
	if left == right {
		return true
	}
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	if leftErr != nil || rightErr != nil {
		return false
	}
	return leftAbs == rightAbs
}

func fileSize(info os.FileInfo) int64 {
	if info == nil {
		return 0
	}
	return info.Size()
}
