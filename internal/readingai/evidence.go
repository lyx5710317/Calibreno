package readingai

import "dalibre/internal/readingtext"

// PrepareEvidence has no history parameter. Only the explicitly retained
// book excerpts can be combined with this question. The search terms,
// navigation anchors, section names and exact reading position stay local.
func (c *Client) PrepareEvidence(scope Scope, mode Mode, question string, sources []Fragment) (*Prepared, error) {
	if !scope.IsSearch() || len(sources) > readingtext.MaxHits {
		return nil, ErrInput
	}
	for _, s := range sources {
		if !s.Valid() || s.Section < 1 || s.Range == "" || s.Quote != "" {
			return nil, ErrInput
		}
	}
	p, err := c.prepare(mode, question, sources, true)
	if err != nil {
		return nil, err
	}
	p.system = "本轮只提供若干筛选后的原文片段，编号仅用于引用，不能当作章节顺序。不得推测未提供的情节、结局或人物身份。每条事实都要紧跟对应的编号，如 [1]，区分原文与推断。缺少依据时明确说明缺口，不编造引用。" +
		"核对每条证据中的人物、时间、条件和动作，后续变化应更新先前状态。不要把先后发生写成因果，推断不得与原文冲突。用 Markdown 短段落，段间空一行。"
	if scope == ReadSoFar {
		p.system += "阅读范围止于读者当前页，请避免剧透。"
	}
	switch mode {
	case Characters:
		p.system += "梳理人物、称呼、行动和人物间的关系，逐项给出证据。同名或别名没有充分依据时分开列出。区分过去与现在的身份，保留时间、地点和职务的对应关系。"
	case Outline:
		p.system += "按材料中的情节或论证脉络给出分层结构大纲，用列表指出各部分的作用、转折和缺失环节。时间、地点、期限和数字必须写明对应的人、职务或事件。"
	case Report:
		p.system += "撰写深读报告，先用一句话回答核心问题。每个期限或数字要写明对应的岗位、地点或事件。通常用独立的三级标题分成「原文与证据」「不同解读」「局限与追问」，结合关键措辞分析，标明推断。用户指定篇幅或格式时优先遵守。短报告每节只保留一句，篇幅很短时省略标题和次要信息，不重复结论，引用也计入字数。"
	}
	return p, nil
}
