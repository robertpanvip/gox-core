// Package probe —— 随机交互与失败现场复现（架构整改阶段 5，P1-7）。
//
// 设计原则（诚实，可复现）：
//   - 固定 seed：相同 seed + 相同初始候选集 → 完全相同的动作序列；
//     所有动作在开局一次性生成，执行期间不再重新随机，避免"边跑边摇"导致不可复现。
//   - 稳定选择器：随机动作基于场景树中出现的稳定选择器（gx-name / data-action /
//     class / id），不依赖硬编码坐标，因此换后端、换机器仍可复现同一意图。
//   - 失败留痕：任何一步失败，保存 seed / 动作序列 / 失败步号 / 快照 / Trace /
//     截图路径 / 环境快照，人工只需 seed 即可重放。
//   - 不伪装：本文件只生成动作与分析结果，不执行、不判定 Pass；执行由 CLI 驱动。
package probe

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrEventNotConsumed 表示合成事件派发后没有节点消费（如点击无 onClick 的节点、
// 滚动不可滚动容器）。在随机交互/压力测试中这是正常的 no-op，不是缺陷；
// 后端 Apply 用 %w 包装此错误，fuzz 用 errors.Is 识别并宽容。
// apps run 等脚本化测试不识别它——那里的动作是精心选择的，未消费意味着脚本错误。
var ErrEventNotConsumed = errors.New("probe: 事件未被消费")

// FuzzConfig 控制随机交互生成。
type FuzzConfig struct {
	Seed     int64    `json:"seed"`               // 随机种子（失败复现的唯一关键信息）
	Steps    int      `json:"steps"`              // 生成的动作条数
	Kinds    []string `json:"kinds,omitempty"`    // 允许的动作 kind，空则取 DefaultFuzzKinds
	ValueLen int      `json:"value_len,omitempty"` // input 随机文本最大长度，0→8
}

// DefaultFuzzKinds 是默认随机动作集合，均为安全、可复现的交互。
var DefaultFuzzKinds = []string{"click", "dblclick", "longpress", "input", "key", "scroll", "wait"}

// Candidate 是场景树中一个可作为交互目标的节点（带稳定选择器）。
type Candidate struct {
	Selector string `json:"selector"` // 可直接填入 Action.NodeID
	Kind     string `json:"kind"`
	Editable bool   `json:"editable,omitempty"` // 是否文本输入类节点
}

// CandidatesFromTree 从一张含树的快照中抽取可交互候选。
// 只收录拥有稳定选择器的节点，跳过根/片段等结构性节点；结果按 selector 排序，
// 使候选顺序与 map 遍历无关，保证随机序列可复现。
func CandidatesFromTree(snap *Snapshot) []Candidate {
	if snap == nil {
		return nil
	}
	seen := map[string]Candidate{}
	var walk func(n *TreeNode)
	walk = func(n *TreeNode) {
		if n == nil {
			return
		}
		if sel := stableSelector(n); sel != "" {
			seen[sel] = Candidate{Selector: sel, Kind: n.Kind, Editable: isEditable(n)}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, root := range snap.Tree {
		walk(root)
	}
	out := make([]Candidate, 0, len(seen))
	for _, c := range seen {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Selector < out[j].Selector })
	return out
}

func stableSelector(n *TreeNode) string {
	if strings.HasPrefix(n.Kind, "#") {
		return ""
	}
	if n.Name != "" {
		return n.Name
	}
	if n.Props != nil {
		if v := n.Props["data-action"]; v != "" {
			return "data-action=" + v
		}
		if v := n.Props["class"]; v != "" {
			return "class=" + v
		}
	}
	if n.ID != "" {
		return "id=" + n.ID
	}
	return ""
}

func isEditable(n *TreeNode) bool {
	k := strings.ToLower(n.Kind)
	if k == "input" || k == "textarea" {
		return true
	}
	if n.Props != nil {
		if n.Props["contenteditable"] == "true" {
			return true
		}
	}
	return false
}

// GenerateSequence 一次性生成整条动作序列。相同 cfg + 相同 cands 得到相同序列。
// CLI 应在加载应用后基于初始快照抽取候选，生成全部动作后逐步执行——这样失败
// 现场只需 seed + 候选来源即可重放，不依赖执行过程中的中间状态。
func GenerateSequence(cfg FuzzConfig, cands []Candidate) []Action {
	kinds := cfg.Kinds
	if len(kinds) == 0 {
		kinds = DefaultFuzzKinds
	}
	steps := cfg.Steps
	if steps < 0 {
		steps = 0
	}
	valueLen := cfg.ValueLen
	if valueLen <= 0 {
		valueLen = 8
	}
	r := rand.New(rand.NewSource(cfg.Seed))
	out := make([]Action, 0, steps)
	var editables, all []Candidate
	for _, c := range cands {
		all = append(all, c)
		if c.Editable {
			editables = append(editables, c)
		}
	}
	for i := 0; i < steps; i++ {
		kind := kinds[r.Intn(len(kinds))]
		a := Action{Kind: kind}
		switch kind {
		case "click", "dblclick", "longpress":
			if len(all) > 0 {
				a.NodeID = all[r.Intn(len(all))].Selector
			}
			if kind == "longpress" {
				a.Ms = 300 + r.Intn(700)
			}
		case "input":
			pool := editables
			if len(pool) == 0 {
				pool = all
			}
			if len(pool) > 0 {
				a.NodeID = pool[r.Intn(len(pool))].Selector
			}
			a.Value = randWord(r, valueLen)
		case "key":
			keys := []string{"Tab", "Enter", "Escape", "ArrowDown", "ArrowUp", "Backspace"}
			a.Value = keys[r.Intn(len(keys))]
			// 键盘事件需派发到具体节点（焦点语义在离屏下用随机候选节点模拟）；
			// 否则后端 Apply 无法定位，随机交互首步即失败。
			if len(all) > 0 {
				a.NodeID = all[r.Intn(len(all))].Selector
			}
		case "scroll":
			a.DeltaY = float64(40 + r.Intn(320))
			if len(all) > 0 {
				a.NodeID = all[r.Intn(len(all))].Selector
			}
		case "wait":
			a.Ms = 50 + r.Intn(200)
		case "drag":
			if len(all) > 0 {
				a.NodeID = all[r.Intn(len(all))].Selector
				// 终点用坐标小位移；drag 终点选择器在真实脚本中另行指定，这里仅给随机位移。
				a.ToX = float64(r.Intn(200))
				a.ToY = float64(r.Intn(200))
			}
		}
		out = append(out, a)
	}
	return out
}

func randWord(r *rand.Rand, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	n := 1 + r.Intn(maxLen)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

// FuzzStatus 是随机交互会话的五态结果。
type FuzzStatus string

const (
	FuzzPASS         FuzzStatus = "PASS"
	FuzzFAIL         FuzzStatus = "FAIL"
	FuzzSKIP         FuzzStatus = "SKIP"
	FuzzUNSUPPORTED  FuzzStatus = "UNSUPPORTED"
	FuzzNOTRUN       FuzzStatus = "NOT_RUN"
)

// FailureArtifact 是一次失败现场的完整留痕，保存后可用 seed 精确复现。
type FailureArtifact struct {
	Version     string            `json:"version"`      // 现场格式版本
	Seed        int64             `json:"seed"`         // 复现种子
	Steps       int               `json:"steps"`        // 计划步数
	App         string            `json:"app"`
	Backend     string            `json:"backend"`
	FailureStep int               `json:"failure_step"` // 失败动作下标（-1 表示加载阶段）
	Actions     []Action          `json:"actions"`      // 完整动作序列（可逐条重放）
	Snapshot    *Snapshot         `json:"snapshot,omitempty"`
	Trace       *RenderTrace      `json:"trace,omitempty"`
	Screenshot  string            `json:"screenshot,omitempty"`     // 失败时刻真实 PNG（相对现场目录，如 failure.png）
	SHA256      string            `json:"screenshot_sha256,omitempty"` // PNG 内容哈希（由 core 对真实文件计算）
	Skip        string            `json:"screenshot_skip,omitempty"`   // 未截图原因（诚实声明，如后端无像素）
	Env         map[string]string `json:"env,omitempty"`        // 影响行为的环境变量
	Error       string            `json:"error"`
	CreatedAt   string            `json:"created_at"`
}

// FailureScreenshot 是失败现场截图决策的结果。
// 三态互斥，绝不混淆：要么有真实 Path+SHA256，要么有 Skip 原因，要么返回 error。
type FailureScreenshot struct {
	Path   string `json:"path,omitempty"`   // 相对现场目录（failure.png）
	SHA256 string `json:"sha256,omitempty"` // 对真实 PNG 文件计算的哈希
	Skip   string `json:"skip,omitempty"`   // 未截图原因
}

// ScreenshotWriter 由 CLI 注入：把失败时刻的真实像素写到 pngPath。
// core 不认识任何后端，只认这个回调；回调失败则整次截图视为失败，不伪造路径。
type ScreenshotWriter func(pngPath string) error

// FailureArtifactDir 返回某 seed 的现场目录路径，供 CLI 在创建/定位现场时复用同一规则。
func FailureArtifactDir(root string, seed int64) string {
	return filepath.Join(root, fmt.Sprintf("seed-%d", seed))
}

// CaptureFailureScreenshot 在失败现场目录导出一张真实 PNG，保持诚实三态：
//   - capable=false：后端声明无像素，返回 Skip 原因，不创建文件；
//   - capable=true 但 write=nil：声明与实现不一致，返回 Skip 原因，不伪造；
//   - write 失败 / 文件为空 / 哈希失败：返回 error，由调用方记入现场；
//   - 成功：返回相对 Path 与对真实文件计算的 SHA256。
func CaptureFailureScreenshot(dir string, capable bool, write ScreenshotWriter) (FailureScreenshot, error) {
	if !capable {
		return FailureScreenshot{Skip: "后端声明 Screenshot=false，无真实像素可导出"}, nil
	}
	if write == nil {
		return FailureScreenshot{Skip: "后端声明支持截图但未提供截图实现"}, nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return FailureScreenshot{}, fmt.Errorf("probe: 创建现场目录 %s: %w", dir, err)
	}
	const name = "failure.png"
	pngPath := filepath.Join(dir, name)
	if err := write(pngPath); err != nil {
		return FailureScreenshot{}, fmt.Errorf("probe: 导出失败现场截图: %w", err)
	}
	info, err := os.Stat(pngPath)
	if err != nil || info.Size() == 0 {
		return FailureScreenshot{}, fmt.Errorf("probe: 失败现场截图为空或不存在: %v", err)
	}
	sha, err := Sha256File(pngPath)
	if err != nil {
		return FailureScreenshot{}, fmt.Errorf("probe: 校验失败现场截图: %w", err)
	}
	return FailureScreenshot{Path: name, SHA256: sha}, nil
}

// NewFailureArtifact 从配置构造一份失败现场骨架，并采集相关环境变量。
func NewFailureArtifact(cfg FuzzConfig, app, backend string, actions []Action) *FailureArtifact {
	env := map[string]string{}
	for _, k := range []string{"GOX_REQUIRE_GPU_OFFSCREEN", "GOX_REPORT_JSON"} {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	return &FailureArtifact{
		Version: "1", Seed: cfg.Seed, Steps: cfg.Steps, App: app, Backend: backend,
		FailureStep: -1, Actions: actions, Env: env,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

// SaveFailureArtifact 把失败现场写入 dir/seed-<seed>/ 目录，返回 manifest 路径。
// 幂等：同 seed 重跑覆盖同一目录（现场只保留最后一次，便于按 seed 定位）。
func SaveFailureArtifact(root string, art *FailureArtifact) (string, error) {
	if art == nil {
		return "", fmt.Errorf("probe: 失败现场为空")
	}
	dir := FailureArtifactDir(root, art.Seed)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("probe: 创建现场目录 %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(art, "", "  ")
	if err != nil {
		return "", err
	}
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, append(data, '\n'), 0644); err != nil {
		return "", err
	}
	return manifest, nil
}
