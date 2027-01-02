// Local call-progress signal only. It is never transmitted to WhatsApp,
// never starts before a confirmed outgoing ringing state, and stops on
// acceptance, failure, cancellation or navigation.
export class CallProgressTone {
  private ctx?: AudioContext
  private oscillator?: OscillatorNode
  private timer?: ReturnType<typeof setInterval>
  async unlock() {
    try {
      if (!this.ctx) this.ctx = new AudioContext()
      if (this.ctx.state === 'suspended') await this.ctx.resume()
    } catch { /* Some browsers require a direct gesture; no fake state. */ }
  }
  start() {
    if (this.timer || this.ctx?.state !== 'running') return
    const pulse = () => {
      if (this.ctx?.state !== 'running') return
      const osc = this.ctx.createOscillator(), gain = this.ctx.createGain()
      osc.frequency.value = 425
      gain.gain.value = .035
      osc.connect(gain); gain.connect(this.ctx.destination)
      this.oscillator = osc
      osc.onended = () => { osc.disconnect(); gain.disconnect(); if (this.oscillator === osc) this.oscillator = undefined }
      osc.start(); osc.stop(this.ctx.currentTime + 1)
    }
    pulse(); this.timer = setInterval(pulse, 5000)
  }
  stop() {
    if (this.timer) clearInterval(this.timer)
    this.timer = undefined
    try { this.oscillator?.stop() } catch { /* Already ended. */ }
    this.oscillator = undefined
  }
  dispose() { this.stop(); void this.ctx?.close().catch(() => {}); this.ctx = undefined }
}
