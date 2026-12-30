package readingai

import "dalibre/internal/readingtext"

// PrepareEvidence starts without prior turns. Only a ReadSoFar request can
// subsequently attach reviewed history with WithHistory. The search terms,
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
	p.historyScope = scope
	p.system = questionRule + citationRule(len(sources)) + "只提供了筛选后的片段。编号仅用于引用，不能据此推断章节、时序或情节连续。引号内逐字照录，推断需标明并给出依据。" +
		"按原文核对人物、时间、条件和动作，分清约定与实际行为，交代状态变化。不要把先后发生写成因果。证据有缺口就说明，未提及不等于从未发生。不补写情节、结局或身份。默认用 Markdown 短段落，段间空一行。"
	if scope == ReadSoFar {
		p.system += "阅读范围止于读者当前页，请避免剧透，不能用后文补全身份或关系。即使问题提到全书，也只概括已读片段并说明范围。"
	} else {
		p.system += "全书是取材范围，只看到了部分片段。概括时说明取样局限，不声称读完全书。"
	}
	// Two pairs of shortcuts share a mode. The edited question chooses the
	// task within each pair, even after a language or length change.
	switch mode {
	case Characters:
		p.system += "人物分析聚焦所问对象，用具体言行支持判断，不把观察、误判或事件起因当作动机。提取角色时逐人简列，排除组织、地点和章节标题，不复述事迹。" +
			"只在原文能确认是同一人时合并别名。仅同名或同职要分开，指代不清就注明。写清关系双方及方向，不能凭同场出现或称呼认定亲属。区分过去与现在的身份，职务、地点和任期逐人对应。" +
			"原文未说明性别时，全文用姓名或职务指称人物，避免使用他、她等有性别的代词。只输出核对后的成稿，不写修订过程或旁白。"
	case Outline:
		p.system += "概括时先点明有依据的主题，再对照片段中的呼应和转折。只保留支撑主线的细节。要求大纲或未指定任务时才分层列出情节或论证及各部分的作用。时间、地点、期限和数字必须写明对应的人、职务或事件。"
	case Report:
		p.system += "撰写深读报告，先用一句话回答核心问题。每个期限或数字要写明对应的岗位、地点或事件。通常用独立的三级标题分成「原文与证据」「不同解读」「局限与追问」，结合关键措辞分析，标明推断。" +
			"优先遵守用户指定的篇幅和格式。指定字数上限时，正文按上限的八成安排，为引用、标点和换行留出余量。短报告直接把证据和编号写进分析，省略标题、情节复述和重复的结论。保留问题要求的各项内容，用一个具体追问点明证据的局限。"
	}
	return p, nil
}
