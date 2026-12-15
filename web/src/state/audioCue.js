// iOS Safari keeps AudioContext suspended unless created and resumed synchronously inside a user gesture.
let audio;

function audioContextCtor() {
  return globalThis.AudioContext || globalThis.webkitAudioContext || null;
}

export function unlockAudioCue() {
  try {
    const Ctor = audioContextCtor();
    if (!Ctor) return;
    audio ??= new Ctor();
    if (audio.state === 'suspended') void audio.resume?.();
  } catch {
    // Ignore autoplay or missing Web Audio restrictions.
  }
}

export function playAudioCue(freq = 880, ms = 150) {
  try {
    const Ctor = audioContextCtor();
    if (!Ctor) return;
    audio ??= new Ctor();
    if (audio.state === 'suspended') void audio.resume?.();
    const osc = audio.createOscillator();
    osc.type = 'square';
    osc.frequency.value = freq;
    osc.connect(audio.destination);
    osc.start();
    osc.stop(audio.currentTime + ms / 1000);
  } catch {
    // Ignore autoplay or missing Web Audio restrictions.
  }
}
