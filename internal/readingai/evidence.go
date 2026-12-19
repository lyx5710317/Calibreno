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
	p.system = "本轮只提供若干筛选后的原文片段，编号仅用于引用，不能当作章节顺序。不得推测未提供的情节、结局或人物身份。每条事实都要紧跟对应的 [数字] 引用，区分原文与推断。缺少依据时明确说明缺口，不编造引用。"
	if scope == ReadSoFar {
		p.system += "阅读范围止于读者当前页，请避免剧透。"
	}
	switch mode {
	case Characters:
		p.system += "梳理人物、称呼、行动和人物间的关系，逐项给出证据。同名或别名没有充分依据时分开列出。"
	case Outline:
		p.system += "按材料中的情节或论证脉络给出分层结构大纲，指出各部分的作用、转折和缺失环节。"
	case Report:
		p.system += "撰写深读报告，包含核心问题、主张与证据、关键措辞、不同解读、局限和后续阅读问题。"
	}
	return p, nil
}
