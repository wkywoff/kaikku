const NOT_FOUND = 404;

export const isGone = (e) => e.status === NOT_FOUND;

export const loadError = (e, shown) => (shown && !isGone(e) ? '' : e.message);
