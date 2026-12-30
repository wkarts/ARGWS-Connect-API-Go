export const VIDEO_HEADER_BYTES = 16
export const VIDEO_MAX_FRAME_BYTES = 8 * 1024 * 1024

export type VideoAccessUnit = { data: Uint8Array; timestampUs: number; keyFrame: boolean }

// RFC 6381 avc1.PPCCLL comes from the SPS profile/compatibility/level bytes.
// H.264 Annex-B may carry multiple NAL units and either start-code length.
export function h264DecoderCodec(data: Uint8Array): string | null {
  let spsStart = -1
  let selected: string | null = null
  const inspect = (end: number) => {
    if (spsStart < 0) return
    if (end - spsStart < 4) throw new Error('SPS de vídeo incompleto.')
    const codec = `avc1.${[data[spsStart + 1], data[spsStart + 2], data[spsStart + 3]].map(byte => byte.toString(16).padStart(2, '0')).join('').toUpperCase()}`
    if (selected && selected !== codec) throw new Error('Perfis H.264 incompatíveis no mesmo quadro.')
    selected = codec
  }
  for (let index = 0; index + 3 < data.length; index += 1) {
    if (data[index] !== 0 || data[index + 1] !== 0) continue
    const prefix = data[index + 2] === 1 ? 3 : data[index + 2] === 0 && data[index + 3] === 1 ? 4 : 0
    if (!prefix) continue
    inspect(index)
    const nal = index + prefix
    spsStart = nal < data.length && (data[nal] & 0x1f) === 7 ? nal : -1
    index = nal - 1
  }
  inspect(data.length)
  return selected
}

export function encodeVideoFrame(frame: VideoAccessUnit, maxBytes = VIDEO_MAX_FRAME_BYTES): ArrayBuffer {
  if (!frame.data.byteLength || frame.data.byteLength > maxBytes || !Number.isSafeInteger(frame.timestampUs) || frame.timestampUs < 0) {
    throw new Error('Quadro de vídeo inválido.')
  }
  const packet = new ArrayBuffer(VIDEO_HEADER_BYTES + frame.data.byteLength)
  const view = new DataView(packet)
  view.setUint16(0, 0x4356)
  view.setUint8(2, 1)
  view.setUint8(3, frame.keyFrame ? 1 : 0)
  view.setBigUint64(4, BigInt(frame.timestampUs))
  view.setUint32(12, frame.data.byteLength)
  new Uint8Array(packet, VIDEO_HEADER_BYTES).set(frame.data)
  return packet
}

export function decodeVideoFrame(packet: ArrayBuffer, maxBytes = VIDEO_MAX_FRAME_BYTES): VideoAccessUnit {
  if (packet.byteLength <= VIDEO_HEADER_BYTES || packet.byteLength > maxBytes + VIDEO_HEADER_BYTES) {
    throw new Error('Tamanho do quadro de vídeo inválido.')
  }
  const view = new DataView(packet)
  if (view.getUint16(0) !== 0x4356 || view.getUint8(2) !== 1 || (view.getUint8(3) & ~1) !== 0) {
    throw new Error('Formato do quadro de vídeo inválido.')
  }
  const length = view.getUint32(12)
  const timestampUs = Number(view.getBigUint64(4))
  if (length !== packet.byteLength - VIDEO_HEADER_BYTES || !Number.isSafeInteger(timestampUs)) {
    throw new Error('Cabeçalho do quadro de vídeo inválido.')
  }
  return { data: new Uint8Array(packet, VIDEO_HEADER_BYTES), timestampUs, keyFrame: Boolean(view.getUint8(3) & 1) }
}

// H.264 Display Orientation SEI (payload type 47). The native WhatsApp RTP
// extension ID is not negotiated in this driver, so do not guess a CVO byte.
// CV v1 remains unchanged; raw Annex-B already carries genuine SEI when sent.
export type VideoOrientation = { rotation: number; flipX: boolean; flipY: boolean }
const neutralOrientation = (): VideoOrientation => ({ rotation: 0, flipX: false, flipY: false })
function orientationSEI(nal: Uint8Array): VideoOrientation | undefined {
  if (nal.length < 3 || nal.length > 64 * 1024) return
  const rbsp: number[] = []
  let zeros = 0
  for (let i = 1; i < nal.length; i++) {
    const b = nal[i]
    if (zeros >= 2 && b === 3 && i + 1 < nal.length && nal[i + 1] <= 3) { zeros = 0; continue }
    rbsp.push(b); zeros = b === 0 ? zeros + 1 : 0
  }
  let at = 0
  let orientation: VideoOrientation | undefined
  while (at < rbsp.length && !(rbsp[at] === 0x80 && at === rbsp.length - 1)) {
    let type = 0, length = 0
    while (at < rbsp.length && rbsp[at] === 255) { type += 255; at++ }
    if (at === rbsp.length) break
    type += rbsp[at++]
    while (at < rbsp.length && rbsp[at] === 255) { length += 255; at++ }
    if (at === rbsp.length) break
    length += rbsp[at++]
    if (length > rbsp.length - at) break
    if (type === 47 && length >= 1) {
      const a = rbsp[at]
      if (a & 0x80) orientation = neutralOrientation()
      else if (length >= 3) {
        // 16-bit anticlockwise rotations: quarter turns are 0x4000,
        // 0x8000 and 0xC000. Only exact cardinal rotations are supported.
        const raw = ((a & 0x1f) << 11) | (rbsp[at + 1] << 3) | (rbsp[at + 2] >>> 5)
        if (raw % 16384 === 0) orientation = { rotation: (360 - raw / 16384 * 90) % 360, flipX: Boolean(a & 0x40), flipY: Boolean(a & 0x20) }
      }
    }
    at += length
  }
  return orientation
}
export function h264DisplayOrientation(data: Uint8Array): VideoOrientation | undefined {
  const prefix = (i: number) => data[i] === 0 && data[i + 1] === 0 ? data[i + 2] === 1 ? 3 : data[i + 2] === 0 && data[i + 3] === 1 ? 4 : 0 : 0
  // SEI precedes coded picture slices; cap header inspection independent of
  // the wire frame cap. A malformed or unknown message is not an orientation.
  const limit = Math.min(data.length, 128 * 1024)
  let result: VideoOrientation | undefined
  for (let i = 0; i + 3 < limit;) {
    const size = prefix(i)
    if (!size) { i++; continue }
    const start = i + size
    if (start >= limit) break
    const type = data[start] & 0x1f
    if (type >= 1 && type <= 5) break
    let end = start + 1
    while (end < limit && !prefix(end)) end++
    if (type === 6 && (end < limit || limit === data.length)) result = orientationSEI(data.subarray(start, end)) ?? result
    i = end
  }
  return result
}
