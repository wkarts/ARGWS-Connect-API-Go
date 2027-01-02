const replacements: Array<[RegExp, string]> = [
  [/manager/gi, 'aplicação'],
  [/engine/gi, 'serviço'],
  [/telemetr(?:y|ia)/gi, 'monitoramento'],
  [/licen[cs](?:e|ing|iamento|a)/gi, 'autorização'],
  [/tenant/gi, 'ambiente'],
  [/partner/gi, 'conta'],
  [/platform/gi, 'aplicação'],
  [/fastapi|python|node(?:\.js)?|vue(?:\.js)?/gi, 'serviço'],
]

export function friendlyError(input: unknown, fallback = 'Não foi possível concluir a operação.') {
  const cause = input as { name?: unknown; message?: unknown } | null
  if (String(cause?.name || '') === 'AbortError') {
    return 'A solicitação demorou mais que o esperado. O áudio continua selecionado; confira a fila e tente novamente.'
  }
  let text = input instanceof Error ? input.message : String(input || fallback)
  if (/^não foi possível concluir a operação\.?$/i.test(text.trim())) text = fallback
  for (const [pattern, replacement] of replacements) text = text.replace(pattern, replacement)
  if (/failed to fetch|networkerror|load failed/i.test(text)) return 'Não foi possível se comunicar com o serviço. Tente novamente em instantes.'
  if (/^Invalid international recipient phone/i.test(text)) return 'Informe o número internacional completo. Nenhuma mensagem foi enviada.'
  if (/^Recipient could not be confirmed on WhatsApp/i.test(text)) return 'O número não foi confirmado pelo WhatsApp. Nenhuma mensagem foi enviada.'
  if (/^Recipient identity is ambiguous/i.test(text)) return 'O WhatsApp retornou identificadores conflitantes. Nenhuma mensagem foi enviada.'
  if (/^WhatsApp connection unavailable/i.test(text)) return 'A conexão WhatsApp está indisponível. Confira o estado da instância e da mensagem antes de tentar novamente.'
  if (/^Recipient Signal session unavailable/i.test(text)) return 'Não foi possível abrir a sessão de criptografia do destinatário. Confira o estado da mensagem.'
  if (/^WhatsApp request timed out/i.test(text)) return 'O WhatsApp não confirmou a operação a tempo. Confira o estado antes de tentar novamente.'
  if (/^WhatsApp request rate limited/i.test(text)) return 'O WhatsApp limitou as solicitações. Confira o estado da mensagem e aguarde antes de tentar novamente.'
  if (/^WhatsApp rejected the protocol request/i.test(text)) return 'O WhatsApp rejeitou a solicitação do protocolo' + (text.match(/\(code (\d+)\)/)?.[1] ? ' (código ' + text.match(/\(code (\d+)\)/)?.[1] + ')' : '') + '. Confira o estado da mensagem.'
  if (/^WhatsApp rejected the message/i.test(text)) return 'O WhatsApp rejeitou a mensagem. Confira o estado da mensagem.'
  if (/^Invalid WhatsApp recipient identity/i.test(text)) return 'Identidade de destinatário inválida. Nenhuma mensagem foi enviada.'
  if (/^WhatsApp session store busy/i.test(text)) return 'O banco de sessões WhatsApp está ocupado. Confira a instância e o estado da mensagem.'
  if (/^WhatsApp session storage full/i.test(text)) return 'O armazenamento das sessões WhatsApp está sem espaço. Confira a instância e o estado da mensagem.'
  if (/^WhatsApp session storage failure/i.test(text)) return 'Falha no armazenamento da sessão WhatsApp. Confira a instância e o estado da mensagem.'
  if (/^WhatsApp network failure/i.test(text)) return 'Falha de comunicação com o WhatsApp. Confira o estado da mensagem antes de tentar novamente.'
  if (/^WhatsApp send could not be confirmed/i.test(text)) return 'O envio não foi confirmado pelo WhatsApp. Confira o estado da instância e da mensagem.'
  if (/401|unauthor/i.test(text)) return 'Sua sessão expirou. Entre novamente.'
  if (/403|forbidden/i.test(text)) return 'Você não possui acesso a esta ação.'
  return text || fallback
}
