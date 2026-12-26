import { readable } from 'svelte/store';

const GLIDE_MS = 400;
const SHORTEST_WAIT_MS = 16;
const BACKWARD_JITTER = 0.25;
const LARGEST_LAG = 1.5;

export function glideStepMs(duration) {
  const widestBar = window.innerWidth * (window.devicePixelRatio || 1);
  const pixelsPerSecond = duration > 0 ? widestBar / duration : 1;
  return Math.max(SHORTEST_WAIT_MS, GLIDE_MS / Math.max(1, Math.ceil(pixelsPerSecond)));
}

const ease = (part) => part * part * (3 - 2 * part);

export function createSmoothTime(state, position) {
  let jumped = true;

  const { subscribe } = readable(0, (set) => {
    let frame = 0;
    let timer = 0;
    let shown = 0;
    let from = 0;
    let to = 0;
    let duration = 0;
    jumped = true;

    const jumpTo = (time) => {
      jumped = false;
      shown = from = to = time;
      set(shown);
    };
    const isElsewhere = (time) => jumped || time < shown - BACKWARD_JITTER || time > shown + LARGEST_LAG;
    const glide = (time) => {
      const second = Math.floor(time);
      if (second > to) {
        from = shown;
        to = second;
      }
      const part = Math.min(1, Math.max(0, ((time - to) * 1000) / GLIDE_MS));
      shown = Math.max(shown, from + (to - from) * ease(part));
      set(shown);
      return shown < to;
    };
    const show = () => {
      frame = 0;
      const time = position();
      if (isElsewhere(time)) jumpTo(time);
      const gliding = glide(time);
      const untilNextSecond = (Math.floor(time) + 1 - time) * 1000;
      timer = setTimeout(showNextFrame, gliding ? glideStepMs(duration) : Math.max(SHORTEST_WAIT_MS, untilNextSecond));
    };
    const showNextFrame = () => {
      clearTimeout(timer);
      if (!frame) frame = requestAnimationFrame(show);
    };
    const stop = () => {
      clearTimeout(timer);
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
    };
    const unsubscribe = state.subscribe((s) => {
      if (s.isPlaying && typeof requestAnimationFrame === 'function') {
        duration = s.duration;
        showNextFrame();
        return;
      }
      stop();
      if (isElsewhere(s.currentTime)) jumpTo(s.currentTime);
    });
    return () => {
      unsubscribe();
      stop();
    };
  });

  return {
    subscribe,
    jump: () => {
      jumped = true;
    },
  };
}
