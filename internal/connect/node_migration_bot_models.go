package connect

import "strings"

// Audited scalar columns shared by the Node PostgreSQL and MySQL schemas.
// No relation fields or provider session credentials are selected.
type nodeBotModel struct{ table, provider, kind, fields, fallback string }

var nodeBotModels = []nodeBotModel{
	{"OpenaiCreds", "openai", "credential", "id:s,name:s,apiKey:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"OpenaiBot", "openai", "bot", "id:s,enabled:b,description:s,botType:s,assistantId:s,functionUrl:s,model:s,systemMessages:j,assistantMessages:j,userMessages:j,maxTokens:i,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,splitMessages:b,timePerChar:i,ignoreJids:j,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,openaiCredsId:s,instanceId:s", ""},
	{"Typebot", "typebot", "bot", "id:s,enabled:b,description:s,url:s,typebot:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,createdAt:t,updatedAt:t,ignoreJids:j,triggerType:s,triggerOperator:s,triggerValue:s,splitMessages:b,timePerChar:i,instanceId:s", ""},
	{"Dify", "dify", "bot", "id:s,enabled:b,description:s,botType:s,apiUrl:s,apiKey:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"ConnectBot", "connectBot", "bot", "id:s,enabled:b,description:s,apiUrl:s,apiKey:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"Flowise", "flowise", "bot", "id:s,enabled:b,description:s,apiUrl:s,apiKey:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"N8n", "n8n", "bot", "id:s,enabled:b,description:s,webhookUrl:s,basicAuthUser:s,basicAuthPass:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"ConnectAI", "connectAI", "bot", "id:s,enabled:b,description:s,agentUrl:s,apiKey:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,triggerType:s,triggerOperator:s,triggerValue:s,createdAt:t,updatedAt:t,instanceId:s", ""},
	{"OpenaiSetting", "openai", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,speechToText:b,createdAt:t,updatedAt:t,openaiCredsId:s,openaiIdFallback:s,instanceId:s", "openaiIdFallback"},
	{"TypebotSetting", "typebot", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,typebotIdFallback:s,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,instanceId:s", "typebotIdFallback"},
	{"DifySetting", "dify", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,difyIdFallback:s,instanceId:s", "difyIdFallback"},
	{"ConnectBotSetting", "connectBot", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,botIdFallback:s,instanceId:s", "botIdFallback"},
	{"FlowiseSetting", "flowise", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,flowiseIdFallback:s,instanceId:s", "flowiseIdFallback"},
	{"N8nSetting", "n8n", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,n8nIdFallback:s,instanceId:s", "n8nIdFallback"},
	{"ConnectAISetting", "connectAI", "settings", "id:s,expire:i,keywordFinish:s,delayMessage:i,unknownMessage:s,listeningFromMe:b,stopBotFromMe:b,keepOpen:b,debounceTime:i,ignoreJids:j,splitMessages:b,timePerChar:i,createdAt:t,updatedAt:t,connectAIIdFallback:s,instanceId:s", "connectAIIdFallback"},
}

func nodeBotTableList() []nodeTable {
	var out []nodeTable
	for _, spec := range nodeBotModels {
		var cols []string
		for _, field := range strings.Split(spec.fields, ",") {
			name, _, _ := strings.Cut(field, ":")
			cols = append(cols, "\""+name+"\"")
		}
		out = append(out, nodeTable{spec.table, strings.Join(cols, ",")})
	}
	return out
}
func nodeBotSpec(table string) (nodeBotModel, bool) {
	for _, spec := range nodeBotModels {
		if spec.table == table {
			return spec, true
		}
	}
	return nodeBotModel{}, false
}
func nodeBotFieldKind(table, column string) string {
	if spec, ok := nodeBotSpec(table); ok {
		for _, entry := range strings.Split(spec.fields, ",") {
			name, kind, _ := strings.Cut(entry, ":")
			if name == column {
				return kind
			}
		}
	}
	return ""
}
