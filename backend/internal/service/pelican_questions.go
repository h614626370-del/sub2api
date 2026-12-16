package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const PelicanQuestionBankVersion = "svg-motion-v2"
const PelicanPromptModeRandom = "random"

// PelicanQuestion is immutable evidence copied into each result, including the
// visual review rubric. Transport success is not a judgment of drawing quality.
type PelicanQuestion struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	RoundID  string   `json:"round_id"`
	Source   string   `json:"source"`
	Prompt   string   `json:"prompt"`
	Criteria []string `json:"criteria"`
}

type pelicanQuestionTask struct {
	id       string
	task     string
	criteria []string
}

// Each task pairs a cyclic character animation with its own visual rubric.
var pelicanQuestionBank = []pelicanQuestionTask{
	{"pelican-bicycle", "鹈鹕骑自行车：画出长喙和喉囊、双轮车架、脚踏与腿部联动，背景路标向后移动。", []string{"长喙与喉囊清晰可辨", "两轮、车架及脚踏结构完整", "车轮转动与双腿踩踏连续协调", "路标向后移动，角色保持在画面内"}},
	{"penguin-bicycle", "企鹅骑自行车：画出黑白身体和短喙、双轮车架、脚踏与双脚联动，背景冰块向后移动。", []string{"黑白身体与短喙清晰可辨", "两轮、车架及脚踏结构完整", "车轮转动与双脚踩踏连续协调", "冰块向后移动，角色保持在画面内"}},
	{"rabbit-scooter", "兔子骑双轮滑板车：画出长耳、踏板和车把，一脚站立、另一脚蹬地后收回，背景草丛向后移动。", []string{"长耳与兔子轮廓清晰可辨", "两轮、踏板及车把结构完整", "车轮转动与单腿蹬地收回连续协调", "草丛向后移动，角色保持在画面内"}},
	{"otter-scooter", "水獭骑双轮滑板车：画出圆耳和长尾、踏板和车把，一脚站立、另一脚蹬地后收回，背景石块向后移动。", []string{"圆耳与长尾清晰可辨", "两轮、踏板及车把结构完整", "车轮转动与单腿蹬地收回连续协调", "石块向后移动，角色保持在画面内"}},
	{"crocodile-bicycle", "鳄鱼骑自行车：画出长吻、尖牙和带背鳞的长尾，双腿交替踩踏带动车轮，嘴巴一张一合，尾尖拖地扫起小片尘土。", []string{"长吻、尖牙和背鳞清晰可辨", "双轮车架和脚踏结构完整", "双腿随脚踏转动，车轮同步前进", "嘴巴开合，尾尖扫地处扬起尘土"}},
	{"elephant-unicycle", "大象骑独轮车：大耳朵的大象坐在迷你独轮车上，双脚交替踩动车轴两侧的踏板，身体左右摇晃，长鼻子向相反方向摆动保持平衡。", []string{"大耳朵和长鼻子清晰可辨", "庞大身体下只有一个小车轮", "双脚贴合踏板并随车轮转动", "鼻子与身体左右反向摆动"}},
	{"trex-bicycle", "霸王龙骑自行车：画出大脑袋、短前爪和粗壮后腿，后腿蹬动车轮，两只小短爪反复伸向车把却总差一点，长尾上下摆动保持平衡。", []string{"大头、短前爪与粗壮后腿比例鲜明", "双轮车架和车把清晰可见", "后腿踩踏与车轮旋转协调", "前爪伸向车把仍留有间隙，长尾随之摆动"}},
	{"ostrich-skateboard", "鸵鸟滑滑板：画出长脖子、蓬松尾羽和两条细长腿，一脚稳踩滑板，另一脚向后蹬地再收回，滑行时脖子前后弹动，路面标线向后掠过。", []string{"长颈、长腿与尾羽清晰可辨", "滑板有板面和滚动的小轮", "支撑脚留在板上，另一脚蹬地后收回", "脖子前后弹动，路面标线向后移动"}},
	{"corgi-hurdles", "柯基狗跨栏：黄白相间的柯基竖着大耳朵，四条短腿飞快奔跑，遇到矮栏时后腿蹬地起跳，圆肚皮刚好擦过横杆上方，前爪先落地再继续跑。", []string{"竖耳、短腿和黄白毛色清晰可辨", "矮栏迎面移来，起跳时机与栏位吻合", "后腿蹬地，腹部贴近横杆但不穿过", "前爪先着地并自然衔接下一轮奔跑"}},
	{"flamingo-stilts", "火烈鸟踩高跷：粉色火烈鸟弯着长脖子，两条细长腿各踩一根高跷，左右交替抬起迈步，每次落地都摇晃一下，张开翅膀稳住身体。", []string{"粉色羽毛、弯颈和长腿清晰可辨", "两脚分别固定在两根高跷的踏板上", "高跷交替抬起迈步，支撑端不悬空", "落地时身体摇晃，双翅展开后收拢"}},
	{"rooster-exercise-bike", "公鸡骑健身单车：红冠公鸡在固定底座的健身单车上奋力踩踏，双爪交替带动飞轮旋转，鸡冠随着脑袋上下颠动，尾羽不时飘落一根。", []string{"红鸡冠、尖喙与弯曲尾羽清晰可辨", "单车底座固定，车身不向前移动", "双爪贴合脚踏，飞轮随踩踏旋转", "鸡冠上下颠动，脱落的尾羽缓缓飘下"}},
}

func builtinPelicanQuestionBank() *PelicanQuestionBank {
	entries := make([]PelicanQuestionEntry, len(pelicanQuestionBank))
	for i, task := range pelicanQuestionBank {
		entries[i] = PelicanQuestionEntry{
			ID:       task.id,
			Prompt:   "创建一个独立 HTML，使用内联 SVG 绘制循环的 2D 动画。" + task.task + "不得使用外部资源。",
			Criteria: append([]string(nil), task.criteria...),
		}
	}
	return &PelicanQuestionBank{Questions: entries}
}

// Read before acquiring a lease so a storage failure can be retried next tick.
// Custom prompts and non-SVG probes never need a bank.
func (s *AccountTestService) pelicanBankForPlan(ctx context.Context, cfg *PelicanTestConfig, due time.Time) (*PelicanQuestionBank, error) {
	if cfg == nil || cfg.PromptMode != PelicanPromptModeRandom {
		return nil, nil
	}
	return s.PelicanQuestionBank(ctx, due)
}

func pelicanQuestionIndex(version, roundID string, size int) int {
	digest := sha256.Sum256([]byte(version + ":" + roundID))
	return int(binary.BigEndian.Uint64(digest[:8]) % uint64(size))
}

// selectIndex is injectable for deterministic multi-round tests.
func (bank *PelicanQuestionBank) freeze(cfg *PelicanTestConfig, roundID string, selectIndex func(int) int) *PelicanTestConfig {
	if cfg == nil {
		return nil
	}
	snapshot := *cfg
	snapshot.PelicanQuestion = nil
	if cfg.PromptMode == PelicanPromptModeRandom {
		version, source := PelicanQuestionBankVersion, "builtin:svg-motion"
		if bank.Revision > 0 {
			version, source = fmt.Sprintf("svg-motion-admin-v%d", bank.Revision), "admin:svg-motion"
		}
		index := pelicanQuestionIndex(version, roundID, len(bank.Questions))
		if selectIndex != nil {
			index = selectIndex(len(bank.Questions))
		}
		task := bank.Questions[index]
		snapshot.Prompt = task.Prompt
		snapshot.PelicanQuestion = &PelicanQuestion{
			ID: task.ID, Version: version, RoundID: roundID,
			Source: source, Prompt: snapshot.Prompt,
			Criteria: append([]string{}, task.Criteria...),
		}
	}
	snapshot.ActualPrompt = intelligenceTestPrompt(&snapshot)
	return &snapshot
}

// NewPelicanQuestion prepares a manual round without making an upstream call.
// Clients reuse this snapshot for every account/sample in the comparison.
func (s *AccountTestService) NewPelicanQuestion(ctx context.Context) (*PelicanTestConfig, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	bank, err := s.PelicanQuestionBank(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	return bank.freeze(&PelicanTestConfig{QuestionKind: "pelican", PromptMode: PelicanPromptModeRandom}, "manual:"+hex.EncodeToString(nonce[:]), nil), nil
}

// ResolveManualPelicanQuestion validates the server-issued identity and rebuilds
// its rubric; client-supplied prompt/rubric cannot relabel a question.
func (s *AccountTestService) ResolveManualPelicanQuestion(ctx context.Context, question *PelicanQuestion) (*PelicanTestConfig, error) {
	if question == nil || !strings.HasPrefix(question.RoundID, "manual:") || len(question.RoundID) != len("manual:")+32 {
		return nil, infraerrors.BadRequest("INVALID_PELICAN_ROUND", "invalid pelican question round")
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(question.RoundID, "manual:")); err != nil {
		return nil, infraerrors.BadRequest("INVALID_PELICAN_ROUND", "invalid pelican question round")
	}
	bank, err := s.PelicanQuestionBank(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	cfg := bank.freeze(&PelicanTestConfig{QuestionKind: "pelican", PromptMode: PelicanPromptModeRandom}, question.RoundID, nil)
	if question.ID != cfg.PelicanQuestion.ID || question.Version != cfg.PelicanQuestion.Version {
		return nil, infraerrors.BadRequest("PELICAN_QUESTION_STALE", "pelican question version or identity changed; start a new round")
	}
	return cfg, nil
}

// Only SVG tests can opt into this bank; missing mode keeps legacy plans intact.
func validatePelicanPromptMode(cfg *PelicanTestConfig) error {
	switch cfg.PromptMode {
	case "", "custom":
		return nil
	case PelicanPromptModeRandom:
		if (cfg.QuestionKind != "" && cfg.QuestionKind != "pelican") || cfg.Quality != nil {
			return fmt.Errorf("random SVG questions require a pelican test without automatic grading")
		}
		return nil
	default:
		return fmt.Errorf("invalid pelican prompt mode")
	}
}
