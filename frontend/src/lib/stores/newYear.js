import { readable } from 'svelte/store';

export function isNewYear(date) {
  const month = date.getMonth();
  const day = date.getDate();
  return (month === 11 && day === 31) || (month === 0 && day === 1);
}

export function msUntilNextDay(now) {
  const next = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
  return next - now;
}

const AFTER_MIDNIGHT_MS = 1000;

export const newYear = readable(isNewYear(new Date()), (set) => {
  let timer;
  const schedule = () => {
    timer = setTimeout(() => {
      set(isNewYear(new Date()));
      schedule();
    }, msUntilNextDay(new Date()) + AFTER_MIDNIGHT_MS);
  };
  set(isNewYear(new Date()));
  schedule();
  return () => clearTimeout(timer);
});
