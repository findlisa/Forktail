package chat

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	indexCacheTTL        = 45 * time.Second
	indexMaxCachedRepos  = 6
	indexMaxWalkFiles    = 3000
	indexMaxScanDuration = 90 * time.Millisecond
	indexMaxContentFiles = 1200
	indexMaxFileSize     = 160 * 1024 // 160 KB
	indexMaxReadBytes    = 96 * 1024  // 96 KB per file
	indexMaxTotalBytes   = 20 * 1024 * 1024
)

var indexSkippedDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	".svn":         true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"out":          true,
	"target":       true,
	"vendor":       true,
	".next":        true,
	".nuxt":        true,
	".vite":        true,
	".turbo":       true,
	".cache":       true,
	".idea":        true,
	".vscode":      true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	"env":          true,
	"data":         true,
	"coverage":     true,
	"bin":          true,
	"obj":          true,
	".gradle":      true,
	".mvn":         true,
	"logs":         true,
	"tmp":          true,
	"temp":         true,
}

var indexCodeExts = map[string]bool{
	".go":     true,
	".ts":     true,
	".tsx":    true,
	".js":     true,
	".jsx":    true,
	".mjs":    true,
	".cjs":    true,
	".vue":    true,
	".svelte": true,
	".java":   true,
	".kt":     true,
	".py":     true,
	".rs":     true,
	".cs":     true,
	".cpp":    true,
	".cc":     true,
	".c":      true,
	".h":      true,
	".hpp":    true,
	".php":    true,
	".rb":     true,
	".sql":    true,
	".yaml":   true,
	".yml":    true,
	".toml":   true,
	".json":   true,
	".xml":    true,
	".md":     true,
	".html":   true,
	".css":    true,
	".scss":   true,
	".sh":     true,
	".ps1":    true,
}

type indexedSymbol struct {
	Name      string
	LowerName string
	Line      int
	Preview   string
}

type indexedFile struct {
	RelPath   string
	BaseName  string
	LowerPath string
	LowerBase string
	Ext       string
	IsTest    bool
	Symbols   []indexedSymbol
	RawText   string
	LowerText string
}

type dirBucket struct {
	Path       string
	FileCount  int
	KeyFiles   []string
	SampleFile string
}

type workspaceSnapshot struct {
	RootDir     string
	BuiltAt     time.Time
	TechStack   []string
	TotalFiles  int
	Truncated   bool
	Dirs        []dirBucket
	Files       []indexedFile
	RepoMapZH   string
	RepoMapEN   string
}

type workspaceIndexCache struct {
	mu    sync.Mutex
	items map[string]*workspaceSnapshot
}

var globalWorkspaceIndex = &workspaceIndexCache{
	items: make(map[string]*workspaceSnapshot),
}

func (c *workspaceIndexCache) Get(rootDir string) *workspaceSnapshot {
	cleanRoot := strings.TrimSpace(rootDir)
	if cleanRoot == "" {
		return nil
	}
	absRoot, err := filepath.Abs(cleanRoot)
	if err != nil {
		return nil
	}
	key := strings.ToLower(filepath.Clean(absRoot))

	c.mu.Lock()
	if snap, ok := c.items[key]; ok && time.Since(snap.BuiltAt) <= indexCacheTTL {
		c.mu.Unlock()
		return snap
	}
	c.mu.Unlock()

	snap := buildWorkspaceSnapshot(absRoot)
	if snap == nil {
		return nil
	}

	c.mu.Lock()
	if len(c.items) >= indexMaxCachedRepos {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.items {
			if oldestKey == "" || v.BuiltAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.BuiltAt
			}
		}
		if oldestKey != "" {
			delete(c.items, oldestKey)
		}
	}
	c.items[key] = snap
	c.mu.Unlock()
	return snap
}

func loadTopLevelGitignoreDirs(absRoot string) map[string]bool {
	out := make(map[string]bool)
	f, err := os.Open(filepath.Join(absRoot, ".gitignore"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		if strings.ContainsAny(line, "*?[]") {
			continue
		}
		line = strings.TrimPrefix(line, "/")
		line = strings.TrimSuffix(line, "/")
		if line != "" && !strings.Contains(line, "/") {
			out[strings.ToLower(line)] = true
		}
	}
	return out
}

func buildWorkspaceSnapshot(absRoot string) *workspaceSnapshot {
	fi, err := os.Stat(absRoot)
	if err != nil || !fi.IsDir() {
		return nil
	}

	startedAt := time.Now()
	extraSkipped := loadTopLevelGitignoreDirs(absRoot)

	var (
		files         []indexedFile
		dirMap        = make(map[string]*dirBucket)
		techSeen      = make(map[string]bool)
		techList      []string
		totalFiles    int
		truncated     bool
		contentFiles  int
		totalTextSize int
	)

	addTech := func(label string) {
		if !techSeen[label] {
			techSeen[label] = true
			techList = append(techList, label)
		}
	}

	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == absRoot {
			return nil
		}
		name := d.Name()
		lowerName := strings.ToLower(name)
		if d.IsDir() {
			if indexSkippedDirs[lowerName] || extraSkipped[lowerName] || (strings.HasPrefix(name, ".") && name != ".github") {
				return filepath.SkipDir
			}
			return nil
		}

		totalFiles++
		if totalFiles > indexMaxWalkFiles || (totalFiles%128 == 0 && time.Since(startedAt) > indexMaxScanDuration) {
			truncated = true
			return fs.SkipAll
		}

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(name))
		depth := strings.Count(relSlash, "/")

		// Detect tech stack markers in root or 1-level subfolders (e.g. web/package.json)
		if depth <= 1 {
			switch lowerName {
			case "go.mod":
				addTech("Go (" + relSlash + ")")
			case "package.json":
				addTech("Node/Web (" + relSlash + ")")
			case "pom.xml":
				addTech("Java/Maven (" + relSlash + ")")
			case "build.gradle", "build.gradle.kts":
				addTech("Java/Gradle (" + relSlash + ")")
			case "pyproject.toml", "requirements.txt":
				addTech("Python (" + relSlash + ")")
			case "cargo.toml":
				addTech("Rust (" + relSlash + ")")
			}
		}

		// Group into 2-level directory buckets for Repo Map.
		bucketKey := "."
		if slashIdx := strings.Index(relSlash, "/"); slashIdx >= 0 {
			parts := strings.Split(relSlash, "/")
			if len(parts) >= 3 {
				bucketKey = parts[0] + "/" + parts[1]
			} else {
				bucketKey = parts[0]
			}
		}
		bkt := dirMap[bucketKey]
		if bkt == nil {
			bkt = &dirBucket{Path: bucketKey}
			dirMap[bucketKey] = bkt
		}
		bkt.FileCount++
		if isNotableEntryFile(lowerName) && len(bkt.KeyFiles) < 4 {
			bkt.KeyFiles = append(bkt.KeyFiles, name)
		} else if bkt.SampleFile == "" && indexCodeExts[ext] {
			bkt.SampleFile = name
		}

		if !indexCodeExts[ext] {
			return nil
		}
		// Skip minified/lock files from text indexing
		if strings.HasSuffix(lowerName, ".min.js") ||
			strings.HasSuffix(lowerName, ".min.css") ||
			lowerName == "package-lock.json" ||
			lowerName == "pnpm-lock.yaml" ||
			lowerName == "yarn.lock" ||
			lowerName == "go.sum" {
			return nil
		}

		isTest := strings.HasSuffix(lowerName, "_test.go") ||
			strings.Contains(lowerName, ".test.") ||
			strings.Contains(lowerName, ".spec.") ||
			strings.HasPrefix(lowerName, "test_")

		idxFile := indexedFile{
			RelPath:   relSlash,
			BaseName:  name,
			LowerPath: strings.ToLower(relSlash),
			LowerBase: lowerName,
			Ext:       ext,
			IsTest:    isTest,
		}

		// Read source content & extract symbols within budget.
		if contentFiles < indexMaxContentFiles && totalTextSize < indexMaxTotalBytes && ext != ".json" && ext != ".xml" {
			if info, statErr := d.Info(); statErr == nil && info.Size() > 0 && info.Size() <= indexMaxFileSize {
				if rawBytes, readErr := readFilePrefix(path, indexMaxReadBytes); readErr == nil && !looksBinary(rawBytes) {
					raw := string(rawBytes)
					idxFile.RawText = raw
					idxFile.LowerText = strings.ToLower(raw)
					idxFile.Symbols = extractQuickSymbols(raw, ext)
					contentFiles++
					totalTextSize += len(rawBytes)
				}
			}
		}

		files = append(files, idxFile)
		return nil
	})

	dirs := make([]dirBucket, 0, len(dirMap))
	for _, b := range dirMap {
		dirs = append(dirs, *b)
	}
	sort.Slice(dirs, func(i, j int) bool {
		if dirs[i].Path == "." {
			return true
		}
		if dirs[j].Path == "." {
			return false
		}
		if dirs[i].FileCount != dirs[j].FileCount {
			return dirs[i].FileCount > dirs[j].FileCount
		}
		return dirs[i].Path < dirs[j].Path
	})

	snap := &workspaceSnapshot{
		RootDir:    absRoot,
		BuiltAt:    time.Now(),
		TechStack:  techList,
		TotalFiles: totalFiles,
		Truncated:  truncated,
		Dirs:       dirs,
		Files:      files,
	}
	snap.RepoMapZH = formatRepoMap(snap, "zh-CN")
	snap.RepoMapEN = formatRepoMap(snap, "en")
	return snap
}

func isNotableEntryFile(lowerName string) bool {
	switch lowerName {
	case "main.go", "server.go", "app.tsx", "app.vue", "app.ts", "app.js", "index.tsx", "index.ts", "index.js",
		"router.ts", "router.js", "routes.go", "runner.go", "parser.go", "store.go", "config.go",
		"main.py", "app.py", "manage.py", "application.java", "pom.xml", "go.mod", "package.json", "readme.md":
		return true
	}
	return strings.Contains(lowerName, "controller") ||
		strings.Contains(lowerName, "service") ||
		strings.Contains(lowerName, "router") ||
		strings.Contains(lowerName, "handler")
}

func readFilePrefix(path string, maxBytes int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, maxBytes)
	n, err := f.Read(buf)
	if n > 0 {
		return buf[:n], nil
	}
	return nil, err
}

func looksBinary(b []byte) bool {
	limit := len(b)
	if limit > 512 {
		limit = 512
	}
	for i := 0; i < limit; i++ {
		if b[i] == 0 {
			return true
		}
	}
	return false
}

var (
	symGoFuncRe      = regexp.MustCompile(`^func\s+(?:\([^)]+\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	symGoTypeRe      = regexp.MustCompile(`^type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:struct|interface)`)
	symJSExportRe    = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function|class|interface|type)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	symJSConstRe     = regexp.MustCompile(`^export\s+const\s+([A-Za-z_][A-Za-z0-9_]*)\s*[=:]`)
	symPyDefRe       = regexp.MustCompile(`^(?:async\s+)?(?:def|class)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	symJavaClassRe   = regexp.MustCompile(`(?:public|protected|private)?\s*(?:abstract\s+|final\s+)?(?:class|interface|enum|record)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	symJavaRouteRe   = regexp.MustCompile(`@(?:Request|Get|Post|Put|Delete|Patch)Mapping\s*\([^)]*"([^"]+)"`)
	symRustFnRe      = regexp.MustCompile(`^(?:pub\s+)?(?:async\s+)?(?:fn|struct|enum|trait)\s+([A-Za-z_][A-Za-z0-9_]*)`)
)

func extractQuickSymbols(raw, ext string) []indexedSymbol {
	const maxSymbolsPerFile = 24
	var out []indexedSymbol
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if len(out) >= maxSymbolsPerFile {
			break
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		var name string
		switch ext {
		case ".go":
			if m := symGoFuncRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			} else if m := symGoTypeRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			}
		case ".ts", ".tsx", ".js", ".jsx", ".vue", ".svelte", ".mjs", ".cjs":
			if m := symJSExportRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			} else if m := symJSConstRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			}
		case ".py":
			if m := symPyDefRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			}
		case ".java", ".kt", ".cs":
			if m := symJavaRouteRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			} else if m := symJavaClassRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			}
		case ".rs":
			if m := symRustFnRe.FindStringSubmatch(trimmed); m != nil {
				name = m[1]
			}
		}
		if name != "" && len(name) >= 2 {
			preview := trimmed
			if runes := []rune(preview); len(runes) > 72 {
				preview = string(runes[:72]) + "…"
			}
			out = append(out, indexedSymbol{
				Name:      name,
				LowerName: strings.ToLower(name),
				Line:      i + 1,
				Preview:   preview,
			})
		}
	}
	return out
}

func formatRepoMap(snap *workspaceSnapshot, lang string) string {
	if snap == nil || snap.TotalFiles == 0 {
		return ""
	}
	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("[Cove Project Map]\n")
		if len(snap.TechStack) > 0 {
			sb.WriteString("Stack: " + strings.Join(snap.TechStack, ", ") + "\n")
		}
		sb.WriteString("Key directories:\n")
	} else {
		sb.WriteString("[Cove 项目结构地图]\n")
		if len(snap.TechStack) > 0 {
			sb.WriteString("技术栈：" + strings.Join(snap.TechStack, "、") + "\n")
		}
		sb.WriteString("核心目录概览：\n")
	}

	limit := 16
	if len(snap.Dirs) < limit {
		limit = len(snap.Dirs)
	}
	for i := 0; i < limit; i++ {
		d := snap.Dirs[i]
		label := d.Path + "/"
		if d.Path == "." {
			label = "./"
		}
		var notables []string
		if len(d.KeyFiles) > 0 {
			notables = d.KeyFiles
		} else if d.SampleFile != "" {
			notables = []string{d.SampleFile}
		}
		if len(notables) > 0 {
			sb.WriteString(fmt.Sprintf("- %s (%d files: %s)\n", label, d.FileCount, strings.Join(notables, ", ")))
		} else {
			sb.WriteString(fmt.Sprintf("- %s (%d files)\n", label, d.FileCount))
		}
	}
	if lang == "en" {
		sb.WriteString("Fast search tip: prefer `rg --files` / `rg -n` (or built-in Grep/Glob) and skip node_modules/dist/target/.git instead of slow recursive directory walks.")
	} else {
		sb.WriteString("快搜提示：查找代码请优先使用内置 Grep/Glob 或 `rg --files` / `rg -n`（跳过 node_modules/dist/target/.git），避免慢速递归扫描全目录。")
	}
	return strings.TrimSpace(sb.String())
}

// BuildRepoMap returns a compact ~300-token project map for rootDir (cached in memory for 45s).
func BuildRepoMap(rootDir, lang string) string {
	snap := globalWorkspaceIndex.Get(rootDir)
	if snap == nil {
		return ""
	}
	if lang == "en" {
		return snap.RepoMapEN
	}
	return snap.RepoMapZH
}

// --- Sub-20ms Local Pre-Search Hints ---

var (
	latinTokenRe    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_./-]{1,64}`)
	camelBoundaryRe = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

var englishStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "this": true, "that": true,
	"from": true, "have": true, "will": true, "your": true, "into": true, "about": true,
	"file": true, "files": true, "code": true, "make": true, "need": true, "want": true,
	"please": true, "should": true, "could": true, "would": true, "just": true, "also": true,
	"help": true, "check": true, "look": true, "find": true, "show": true, "give": true,
	"update": true, "change": true, "modify": true, "create": true, "remove": true, "delete": true,
	"function": true, "method": true, "class": true, "error": true, "issue": true, "feature": true,
	"work": true, "test": true, "todo": true, "done": true, "next": true, "step": true,
}

var chineseGlueWords = []string{
	"帮我", "请问", "请把", "请帮", "一下", "一个", "这个", "那个", "这些", "那些",
	"怎么", "为什么", "能不能", "可以", "需要", "想要", "希望", "如果", "然后", "并且",
	"或者", "还是", "以及", "还有", "已经", "没有", "现在", "目前", "当前", "刚才",
	"实现", "修改", "修复", "优化", "增加", "添加", "加上", "做成", "支持", "处理",
	"排查", "看看", "检查", "分析", "梳理", "重构", "调整", "改动", "功能", "问题",
	"代码", "文件", "项目", "仓库", "里面", "地方", "部分", "内容", "逻辑", "时候",
	"继续执行", "下一步", "顺便", "直接", "最好", "必须", "应该", "不要", "不能",
}

type queryToken struct {
	Raw      string
	Lower    string
	IsCJK    bool
	Specific bool // file path / CamelCase / snake_case / >=3-char CJK domain term
}

func extractPromptQueryTokens(prompt string) []queryToken {
	clean := strings.TrimSpace(prompt)
	if clean == "" {
		return nil
	}
	if strings.HasPrefix(clean, "[worker_done]") {
		return nil
	}
	if len([]rune(clean)) < 4 {
		return nil
	}
	switch strings.ToLower(clean) {
	case "继续", "好的", "可以", "确认", "谢谢", "收到", "开始", "执行", "ok", "yes", "continue", "go", "proceed":
		return nil
	}

	seen := make(map[string]bool)
	var tokens []queryToken
	addTok := func(raw string, isCJK, specific bool) {
		low := strings.ToLower(strings.TrimSpace(raw))
		if low == "" || seen[low] {
			return
		}
		if !isCJK {
			if len(low) < 3 || englishStopwords[low] {
				return
			}
		} else {
			if len([]rune(low)) < 2 {
				return
			}
		}
		seen[low] = true
		tokens = append(tokens, queryToken{
			Raw:      strings.TrimSpace(raw),
			Lower:    low,
			IsCJK:    isCJK,
			Specific: specific,
		})
	}

	// 1. Extract Latin identifiers, file paths, routes, CamelCase & snake_case parts.
	for _, m := range latinTokenRe.FindAllString(clean, -1) {
		m = strings.Trim(m, ".,;:/-_'\"`")
		if len(m) < 3 {
			continue
		}
		hasSpecial := strings.ContainsAny(m, "._/-") || camelBoundaryRe.MatchString(m)
		addTok(m, false, hasSpecial || len(m) >= 5)

		// Split CamelCase / snake_case / path segments into sub-tokens.
		splitSrc := camelBoundaryRe.ReplaceAllString(m, "$1 $2")
		splitSrc = strings.NewReplacer("_", " ", "-", " ", "/", " ", ".", " ").Replace(splitSrc)
		for _, part := range strings.Fields(splitSrc) {
			if len(part) >= 3 && !englishStopwords[strings.ToLower(part)] {
				addTok(part, false, len(part) >= 5)
			}
		}
	}

	// 2. Extract Chinese domain chunks by removing common conversational glue words & single particles.
	cjkClean := clean
	for _, gw := range chineseGlueWords {
		cjkClean = strings.ReplaceAll(cjkClean, gw, " ")
	}
	var cur []rune
	flushCJK := func() {
		if len(cur) < 2 {
			cur = cur[:0]
			return
		}
		s := string(cur)
		cur = cur[:0]
		// Trim common leading/trailing Chinese particles.
		s = strings.Trim(s, "把给在的了和与对从到里中上下不是有也都就再能要会呢吗吧呀啊请")
		runes := []rune(s)
		if len(runes) < 2 {
			return
		}
		if len(runes) <= 6 {
			addTok(s, true, len(runes) >= 3)
			if len(runes) >= 4 {
				// Also add prefix/suffix 2-char terms (e.g. "黑名单导入" -> "黑名单", "导入")
				addTok(string(runes[:2]), true, false)
				addTok(string(runes[len(runes)-2:]), true, false)
			}
		} else {
			// Split longer clause into 2-char / 3-char overlapping domain probes (capped)
			for i := 0; i+2 <= len(runes) && i < 12; i += 2 {
				end := i + 3
				if end > len(runes) {
					end = len(runes)
				}
				seg := string(runes[i:end])
				addTok(seg, true, len([]rune(seg)) >= 3)
			}
		}
	}
	for _, r := range cjkClean {
		if unicode.Is(unicode.Han, r) {
			cur = append(cur, r)
		} else {
			flushCJK()
		}
	}
	flushCJK()

	// Prioritize more specific and longer tokens first, cap at 12.
	sort.SliceStable(tokens, func(i, j int) bool {
		if tokens[i].Specific != tokens[j].Specific {
			return tokens[i].Specific
		}
		return len(tokens[i].Lower) > len(tokens[j].Lower)
	})
	if len(tokens) > 12 {
		tokens = tokens[:12]
	}
	return tokens
}

// FindPromptCodeHints searches the cached local workspace index in <20ms and returns
// a compact Top-5 candidate file/line hint block for the prompt (or "" if no confident matches).
func FindPromptCodeHints(rootDir, userPrompt, lang string, skipPaths []string) string {
	tokens := extractPromptQueryTokens(userPrompt)
	if len(tokens) == 0 {
		return ""
	}
	snap := globalWorkspaceIndex.Get(rootDir)
	if snap == nil || len(snap.Files) == 0 {
		return ""
	}

	skipSet := make(map[string]bool, len(skipPaths))
	for _, sp := range skipPaths {
		norm := strings.ToLower(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(sp)), "./"))
		if norm != "" {
			skipSet[norm] = true
		}
	}
	promptLower := strings.ToLower(userPrompt)
	wantsTests := strings.Contains(promptLower, "test") || strings.Contains(promptLower, "单测") || strings.Contains(promptLower, "测试")

	type fileMatch struct {
		file         indexedFile
		score        int
		distinctHits int
		bestLine     int
		bestSnippet  string
	}

	var candidates []fileMatch
	for _, f := range snap.Files {
		if skipSet[f.LowerPath] {
			continue
		}
		score := 0
		distinct := 0
		bestLine := 0
		bestSnippet := ""
		bestDetailPriority := 0

		for _, tok := range tokens {
			hit := false
			// 1. Exact filename match (e.g. "App.vue", "server.go")
			if f.LowerBase == tok.Lower || strings.TrimSuffix(f.LowerBase, f.Ext) == tok.Lower {
				score += 48
				hit = true
			} else if strings.Contains(f.LowerBase, tok.Lower) {
				score += 24
				hit = true
			} else if strings.Contains(f.LowerPath, tok.Lower) {
				score += 14
				hit = true
			}

			// 2. Symbol definition match
			for _, sym := range f.Symbols {
				if sym.LowerName == tok.Lower {
					score += 36
					hit = true
					if bestDetailPriority < 3 {
						bestDetailPriority = 3
						bestLine = sym.Line
						bestSnippet = sym.Preview
					}
					break
				} else if strings.Contains(sym.LowerName, tok.Lower) {
					score += 20
					hit = true
					if bestDetailPriority < 2 {
						bestDetailPriority = 2
						bestLine = sym.Line
						bestSnippet = sym.Preview
					}
					break
				}
			}

			// 3. Source content match (especially valuable for Chinese UI text / routes / error messages)
			if f.LowerText != "" {
				if idx := strings.Index(f.LowerText, tok.Lower); idx >= 0 {
					if tok.Specific {
						score += 14
					} else {
						score += 8
					}
					hit = true
					if bestDetailPriority < 1 {
						bestDetailPriority = 1
						bestLine, bestSnippet = extractLineSnippetAtByte(f.RawText, f.LowerText, idx)
					}
				}
			}

			if hit {
				distinct++
			}
		}

		if score == 0 {
			continue
		}
		if distinct >= 2 {
			score += distinct * 10
		}
		if f.IsTest && !wantsTests {
			score -= 14
		}
		// Require solid confidence so we never inject noisy irrelevant files.
		if score < 20 && !(distinct >= 2 && score >= 16) {
			continue
		}
		candidates = append(candidates, fileMatch{
			file:         f,
			score:        score,
			distinctHits: distinct,
			bestLine:     bestLine,
			bestSnippet:  bestSnippet,
		})
	}

	if len(candidates) == 0 {
		return ""
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if candidates[i].distinctHits != candidates[j].distinctHits {
			return candidates[i].distinctHits > candidates[j].distinctHits
		}
		return len(candidates[i].file.RelPath) < len(candidates[j].file.RelPath)
	})

	const maxHints = 5
	if len(candidates) > maxHints {
		candidates = candidates[:maxHints]
	}

	var sb strings.Builder
	if lang == "en" {
		sb.WriteString("[Cove Local Code Hints — pre-matched files you can Read directly]\n")
	} else {
		sb.WriteString("[Cove 本地代码快搜线索 — 可直接 Read 核实，减少盲目翻找]\n")
	}
	for _, c := range candidates {
		if c.bestLine > 0 && c.bestSnippet != "" {
			sb.WriteString(fmt.Sprintf("- %s (L%d: %s)\n", c.file.RelPath, c.bestLine, c.bestSnippet))
		} else {
			sb.WriteString(fmt.Sprintf("- %s\n", c.file.RelPath))
		}
	}
	return strings.TrimSpace(sb.String())
}

func extractLineSnippetAtByte(raw, lower string, lowerIdx int) (int, string) {
	if lowerIdx < 0 || lowerIdx > len(lower) {
		return 0, ""
	}
	lineNum := strings.Count(lower[:lowerIdx], "\n") + 1
	// Find corresponding line in raw text (same line count even if Unicode case folding alters byte offsets).
	lines := strings.Split(raw, "\n")
	if lineNum < 1 || lineNum > len(lines) {
		return lineNum, ""
	}
	snippet := strings.TrimSpace(lines[lineNum-1])
	runes := []rune(snippet)
	if len(runes) > 64 {
		snippet = string(runes[:64]) + "…"
	}
	return lineNum, snippet
}
