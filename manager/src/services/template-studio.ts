// Pure editor/compiler helpers. The server remains the final validator and
// authorizer. Preview never fetches a sender-supplied media or action URL.
import type { LocalTemplate, LocalTemplateButton } from './local-templates'

export type HeaderFormat = 'NONE' | 'TEXT' | 'IMAGE' | 'VIDEO' | 'DOCUMENT'
export interface Draft {
  name: string; language: string; headerFormat: HeaderFormat; header: string; body: string
  footer: string; buttons: LocalTemplateButton[]; securityRecommendation: boolean; expirationMinutes: number | null
}
export interface DeliveryInput {
  body: string[]; buttons: string[]; otp: string
  mediaSource: 'link' | 'id'; media: string; filename: string; mime: string
}
export const characterCount = (value: string) => Array.from(value).length
const validText = (value: string, limit: number) => Boolean(value.trim()) && characterCount(value) <= limit && !value.includes('\0')
export function placeholders(value: string): { count: number; error: string } {
  const positions = new Set(Array.from(value.matchAll(/\{\{([1-9][0-9]*)\}\}/g), match => Number(match[1])))
  const rest = value.replace(/\{\{[1-9][0-9]*\}\}/g, '')
  if (rest.includes('{{') || rest.includes('}}')) return { count: 0, error: 'Use variáveis no formato {{1}}, {{2}}.' }
  const count = positions.size ? Math.max(...positions) : 0
  if (count > 20 || count !== positions.size) return { count: 0, error: 'Use até 20 variáveis consecutivas, começando por {{1}}.' }
  return { count, error: '' }
}
export function substitute(value: string, samples: string[]) {
  return value.replace(/\{\{([1-9][0-9]*)\}\}/g, (match, n) => samples[Number(n)-1] || match)
}
function isURL(value: string) {
  try {
    const address = new URL(value)
    return /^(https?):$/.test(address.protocol) && !!address.hostname && !address.username && !address.password &&
      /^https?:\/\//.test(value) && !/[\0\r\n]/.test(value) && new TextEncoder().encode(value).length <= 4000
  } catch { return false }
}
function validActionURL(value: string) {
  if (!value.endsWith('{{1}}')) return !/[{}]/.test(value) && isURL(value)
  const prefix = value.slice(0, -5)
  if (/[{}]/.test(prefix) || !isURL(prefix) || !isURL(prefix+'exemplo')) return false
  const a = new URL(prefix), b = new URL(prefix+'exemplo')
  return a.host === b.host && a.protocol === b.protocol && /^https?:\/\/[^/?#]+[/?#]/.test(prefix)
}
export function validateDraft(d: Draft): string[] {
  const result: string[] = []
  if (!/^[a-z][a-z0-9_]{0,63}$/.test(d.name)) result.push('Nome: use letras minúsculas, números e sublinhado; comece com uma letra.')
  if (!/^[a-z]{2,3}(?:_[A-Z]{2})?$/.test(d.language)) result.push('Idioma: use um código como pt_BR ou en_US.')
  const otp = d.buttons.some(button => button.type === 'OTP')
  const bodyVars = placeholders(d.body)
  if (bodyVars.error) result.push(bodyVars.error)
  if (otp) {
    if (d.buttons.length !== 1 || d.buttons[0]?.type !== 'OTP') result.push('Autenticação exige exatamente um botão OTP de copiar código.')
    const localized = /^(pt|en)(?:_|$)/.test(d.language)
    if ((d.body !== '' && (!validText(d.body,4096) || bodyVars.count !== 1)) || (d.body === '' && !localized))
      result.push('Informe uma mensagem contendo {{1}} para o código; somente português e inglês têm texto padrão.')
    if (d.securityRecommendation && !localized) result.push('Aviso automático de segurança disponível apenas em português e inglês.')
    if (d.expirationMinutes !== null && (!localized || !Number.isInteger(d.expirationMinutes) || d.expirationMinutes < 1 || d.expirationMinutes > 90))
      result.push('Validade informativa: 1–90 minutos, em português ou inglês.')
    const otpPreview = otpText(d.language, d.body, d.securityRecommendation, d.expirationMinutes).body
    if (!validText(otpPreview,4096)) result.push('A mensagem de autenticação completa excede 4096 caracteres ou está vazia.')
  } else {
    if (!validText(d.body,4096)) result.push('Informe o corpo da mensagem (1–4096 caracteres).')
    if (d.headerFormat === 'TEXT' && (!validText(d.header,60) || /\{\{|\}\}/.test(d.header))) result.push('Cabeçalho de texto: 1–60 caracteres fixos.')
    if (d.footer && (!validText(d.footer,60) || /\{\{|\}\}/.test(d.footer))) result.push('Rodapé: até 60 caracteres fixos.')
    const textParts = [...(d.headerFormat !== 'NONE' ? [d.headerFormat === 'TEXT' ? d.header : ''] : []), d.body, ...(d.footer ? [d.footer] : [])]
    if (characterCount(textParts.join('\n\n')) > 4096) result.push('A composição completa excede 4096 caracteres.')
    const replies = d.buttons.filter(button => button.type === 'QUICK_REPLY').length
    if (d.buttons.length > 10 || replies > 3 || (replies && replies !== d.buttons.length)) result.push('Use até três respostas rápidas ou dez ações, sem misturar os grupos.')
  }
  d.buttons.forEach((button,index) => {
    if (!validText(button.text,25)) result.push('Botão '+(index+1)+': informe o texto (1–25 caracteres).')
    if (button.type === 'URL' && !validActionURL(button.url || '')) result.push('Botão '+(index+1)+': informe uma URL HTTP(S) válida, sem credenciais; variável somente no final do caminho ou consulta.')
    if (button.type === 'PHONE_NUMBER' && !/^\+?[0-9]{8,15}$/.test(button.phone_number || '')) result.push('Botão '+(index+1)+': informe telefone internacional válido.')
  })
  return result
}

export function otpText(language: string, body: string, warning: boolean, expiration: number | null) {
  const pt = /^(pt)(?:_|$)/.test(language)
  const en = /^(en)(?:_|$)/.test(language)
  return {
    body: (body || (pt ? 'Seu código de verificação é {{1}}.' : en ? 'Your verification code is {{1}}.' : '')) +
      (warning ? (pt ? ' Não compartilhe este código com outras pessoas.' : en ? ' Keep this code private.' : '') : ''),
    footer: expiration ? (pt ? 'Código válido por '+expiration+' min.' : en ? 'Code valid for '+expiration+' min.' : '') : '',
  }
}

export function createDeliveryInput(item: LocalTemplate): DeliveryInput {
  const n = placeholders(item.components.find(c=>c.type==='BODY')?.text || '').count
  const buttons = item.components.find(c=>c.type==='BUTTONS')?.buttons || []
  return { body: Array(n).fill(''), buttons: Array(buttons.length).fill(''), otp: '', mediaSource: 'link', media: '', filename: '', mime: '' }
}
export function compileDelivery(item: LocalTemplate, input: DeliveryInput): { args: unknown[]; errors: string[] } {
  const args: unknown[] = [], errors: string[] = []
  const buttons = item.components.find(c=>c.type==='BUTTONS')?.buttons || []
  const body = item.components.find(c=>c.type==='BODY')
  const header = item.components.find(c=>c.type==='HEADER')
  const footer = item.components.find(c=>c.type==='FOOTER')
  if (item.category === 'AUTHENTICATION' || buttons.some(b=>b.type==='OTP')) {
    if (!/^[A-Za-z0-9]{4,15}$/.test(input.otp)) errors.push('Informe o código de autenticação (4–15 letras ou números).')
    const layout = otpText(item.language, body?.text || '', !!body?.add_security_recommendation, footer?.code_expiration_minutes ?? null)
    if (!validText(substitute(layout.body,[input.otp]),4096)) errors.push('A mensagem de autenticação renderizada excede 4096 caracteres.')
    args.push({type:'body',parameters:[{type:'text',text:input.otp}]},{type:'button',index:'0',sub_type:'otp',parameters:[{type:'text',text:input.otp}]})
  } else {
    const n = placeholders(body?.text || '').count
    const values = Array.from({length:n},(_,i)=>input.body[i] || '')
    values.forEach((value,index)=>{if (!validText(value,1024)) errors.push('Informe a variável '+(index+1)+' (até 1024 caracteres).')})
    if (n) args.push({type:'body',parameters:values.map(text=>({type:'text',text}))})
    const parts = [header?.format==='TEXT' ? header.text : '', substitute(body?.text || '', values), footer?.text || ''].filter(Boolean)
    if (characterCount(parts.join('\n\n'))>4096) errors.push('A mensagem renderizada excede 4096 caracteres.')
    const kind = ['IMAGE','VIDEO','DOCUMENT'].includes(header?.format || '') ? header!.format!.toLowerCase() : ''
    if (kind) {
      const source = input.media.trim()
      if (input.mediaSource==='link' ? !isURL(source) : !validText(source,256)) errors.push('Informe o link HTTP(S) ou o ID local da mídia correspondente.')
      if (input.filename && (/[\/\\\0\r\n]/.test(input.filename) || characterCount(input.filename)>255)) errors.push('Nome de arquivo inválido.')
      if (input.mime && (input.mime.length>127 || /[\r\n\0]/.test(input.mime))) errors.push('Tipo MIME inválido.')
      const media = { [input.mediaSource]:source, ...(input.filename?{filename:input.filename}:{}), ...(input.mime?{mime_type:input.mime}:{}) }
      args.push({type:'header',parameters:[{type:kind,[kind]:media}]})
    }
    const seen = new Set<string>()
    buttons.forEach((button,index)=>{
      const value = input.buttons[index] || ''
      let param: Record<string,string> | undefined
      if (button.type==='QUICK_REPLY') {
        if (!validText(value,256) || seen.has(value)) errors.push('Botão '+(index+1)+': informe um identificador exclusivo (até 256 caracteres).')
        seen.add(value); param={type:'payload',payload:value}
      } else if (button.type==='COPY_CODE') {
        if (!validText(value,256)) errors.push('Botão '+(index+1)+': informe o código de cópia.')
        param={type:'coupon_code',coupon_code:value}
      } else if (button.type==='URL' && button.url?.endsWith('{{1}}')) {
        if (!validText(value,1024) || !isURL(button.url.slice(0,-5)+encodeURIComponent(value))) errors.push('Botão '+(index+1)+': informe um complemento válido para a URL.')
        param={type:'text',text:value}
      }
      if (param) args.push({type:'button',index:String(index),sub_type:button.type.toLowerCase(),parameters:[param]})
    })
  }
  return {args,errors}
}

export function deliveryField(button: LocalTemplateButton): string {
  if (button.type==='QUICK_REPLY') return 'Identificador da resposta'
  if (button.type==='COPY_CODE') return 'Código para copiar'
  if (button.type==='URL' && button.url?.endsWith('{{1}}')) return 'Complemento da URL'
  return ''
}
