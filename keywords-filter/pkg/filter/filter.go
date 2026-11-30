package filter

import (
	"bufio"
	"github.com/importcjj/sensitive"
	"keywords-filter/pkg/log"
	"os"
	"regexp"
	"strings"
)

type IFilter interface {
	Validate(text string) (bool, string)
	FindAll(text string) []string
}

type dfaFilter struct {
	filter *sensitive.Filter
}

func (f *dfaFilter) Validate(text string) (bool, string) {
	// 首尾补空格，配合词库里的 " AV " 等英文词条，避免误杀 "have" 等正常单词
	text = " " + strings.Trim(text, " ") + " "
	return f.filter.Validate(text)
}

func (f *dfaFilter) FindAll(text string) []string {
	text = " " + strings.Trim(text, " ") + " "
	list := f.filter.FindAll(text)
	for i := 0; i < len(list); i++ {
		list[i] = strings.Trim(list[i], " ")
	}
	return list
}

var _filter *dfaFilter

func GetFilter() IFilter {
	return _filter
}

func InitFilter(dictFilePath string) {
	if dictFilePath == "" {
		log.Fatal("请指定词库文件")
	}
	if _, err := os.Stat(dictFilePath); os.IsNotExist(err) {
		log.Fatal("词库文件不存在，请指定正确的词库文件: ", dictFilePath)
	}
	f := sensitive.New()
	f.UpdateNoisePattern("") // 不跳过空格，确保英文空格边界规则生效
	if err := f.LoadWordDict(dictFilePath); err != nil {
		log.Fatal("加载词库失败: ", err)
	}
	_filter = &dfaFilter{filter: f}
}

// OverwriteDict 离线词库格式化工具：去重，并为纯英文词条自动前后补空格
func OverwriteDict(dictFilePath string) error {
	file, err := os.Open(dictFilePath)
	if err != nil {
		log.Fatal(err)
		return err
	}
	re := regexp.MustCompile(`\p{Han}+`)
	var lines []string
	seen := make(map[string]struct{})

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if _, ok := seen[line]; ok {
			continue
		}
		seen[line] = struct{}{}
		if re.FindString(line) == "" {
			lines = append(lines, " "+line+" ")
		} else {
			lines = append(lines, line)
		}
	}
	file.Close()

	return os.WriteFile(dictFilePath, []byte(strings.Join(lines, "\n")), 0644)
}