import type { ContactItem } from '@/types/domain'

export function testMessageDestination(typedNumber: string, contact?: ContactItem, provider = ''): string {
  const value = contact ? String(contact.number || contact.rawRef || '').trim() : String(typedNumber || '').trim()
  if (contact && /^\d+(?::\d+)?@lid$/.test(value)) {
    if (provider === 'WHATSAPP-BUSINESS') throw new Error('Este contato ainda não possui telefone conhecido para envio oficial.')
    return value.replace(/:\d+@/, '@')
  }
  const match = /^(\d+)(?::\d+)?@(s\.whatsapp\.net|c\.us)$/.exec(value)
  const candidate = match ? match[1] : value
  if (candidate.includes('@') || !/^\+?[\d\s().-]+$/.test(candidate)) throw new Error('Informe um telefone com código do país, DDD e número.')
  const digits = candidate.replace(/\D/g, '')
  if (!/^[1-9]\d{7,14}$/.test(digits)) throw new Error('Informe um telefone internacional válido, com 8 a 15 dígitos.')
  return digits
}

export function testMessageText(value: string): string {
  const text = String(value || '').trim()
  if (!text || text.length > 4096) throw new Error('Escreva uma mensagem de até 4.096 caracteres.')
  return text
}

export type TestMediaKind = 'image' | 'video' | 'audio' | 'document'
export type TestMediaPayload = { kind: TestMediaKind; mime: string; filename: string; caption: string; voiceNote: boolean }
export const TEST_MEDIA_LIMIT = 20 * 1024 * 1024

// Extension fallback is only for browsers without a MIME value. Unknown
// formats may always be sent as a document, not mislabelled as media.
const extensionMIME: Record<string,string> = {
  jpg:'image/jpeg',jpeg:'image/jpeg',png:'image/png',webp:'image/webp',gif:'image/gif',
  mp4:'video/mp4',webm:'video/webm',mov:'video/quicktime',m4v:'video/mp4',mkv:'video/x-matroska',avi:'video/x-msvideo',
  ogg:'audio/ogg',opus:'audio/ogg',mp3:'audio/mpeg',m4a:'audio/mp4',aac:'audio/aac',wav:'audio/wav',flac:'audio/flac',amr:'audio/amr',
  pdf:'application/pdf',txt:'text/plain',zip:'application/zip',
}

export function testMessageMedia(file: Pick<File,'size'|'name'|'type'> | null, kind: TestMediaKind, caption='', voiceNote=false): TestMediaPayload {
  if (!file || !Number.isFinite(file.size) || file.size <= 0) throw new Error('Selecione um arquivo não vazio.')
  if (file.size > TEST_MEDIA_LIMIT) throw new Error('O limite de mídia do servidor é 20 MiB por envio.')
  if (!['image','video','audio','document'].includes(kind)) throw new Error('Tipo de mídia inválido.')
  const filename = String(file.name || '').split(/[/\\]/).pop()?.replace(/[\x00-\x1f\x7f]/g,'').trim()
  if (!filename) throw new Error('O arquivo precisa ter um nome válido.')
  const ext = filename.split('.').pop()?.toLowerCase() || ''
  const provided = String(file.type || '').trim().toLowerCase()
  const mime = (kind==='audio' && ['ogg','opus'].includes(ext) && (provided==='application/ogg' || provided==='audio/opus')) ? 'audio/ogg'
    : provided && provided !== 'application/octet-stream' ? provided : extensionMIME[ext] || 'application/octet-stream'
  if (!/^[a-z0-9!#$&^_.+-]+\/[a-z0-9!#$&^_.+-]+$/.test(mime)) throw new Error('Tipo de arquivo não reconhecido.')
  if (kind !== 'document' && !mime.startsWith(kind+'/')) throw new Error('Selecione um arquivo compatível com o tipo escolhido ou envie como documento.')
  if (voiceNote && (kind!=='audio' || mime!=='audio/ogg')) throw new Error('Nota de voz exige um arquivo OGG/Opus. Outros áudios podem ser enviados como anexo.')
  const body = kind==='audio' ? '' : String(caption || '').trim()
  if (body.length > 4096) throw new Error('A legenda deve ter até 4.096 caracteres.')
  return {kind,mime,filename,caption:body,voiceNote}
}
