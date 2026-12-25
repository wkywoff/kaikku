#!/bin/sh
set -eu

keep_ytdlp_fresh() {
  sleep 60
  nice update-yt-dlp --restart || true
  hours="${YTDLP_UPDATE_HOURS:-24}"
  [ "$hours" -gt 0 ] 2>/dev/null || return 0
  while sleep "$((hours * 3600))"; do
    nice update-yt-dlp --restart || true
  done
}

case "${1:-api}" in
  api)
    update-yt-dlp --if-broken || echo "update-yt-dlp failed, carrying on without yt-dlp" >&2
    (keep_ytdlp_fresh &)
    exec kaikku-api
    ;;
  worker)
    exec kaikku-worker
    ;;
  migrate)
    exec /app/migrations/migrate.sh
    ;;
  *)
    exec "$@"
    ;;
esac
