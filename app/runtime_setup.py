"""Explicit, administrator-initiated ReDawnUI onboarding."""
from __future__ import annotations

from . import alas, storage

DEFAULT = alas.DEFAULT_URL


def initial() -> bool:
    """Do not show a fresh-install wizard over an existing or pre-mode setup."""
    # Only inspect the presence of historical settings. Do not load secrets
    # into the wizard, and never contact a server as part of this read.
    with storage.db_connect() as db:
        row = db.execute("""
            SELECT NOT EXISTS (SELECT 1 FROM user_alas_configs)
               AND NOT EXISTS (
                SELECT 1 FROM settings WHERE
                    (key IN ('alas_mode', 'alas_token', ?) AND value <> '')
                 OR (key IN ('alas_enabled', 'alas_setup_skipped') AND lower(value) IN ('true','1','on','yes'))
                 OR (key IN ('alas_redawn_ready', '_legacy_alas_token_pending_v1') AND value = 'true')
                 OR (key IN ('alas_base_url', 'alas_redawn_url') AND value NOT IN ('', ?))
                 OR (key = 'alas_current_config' AND value NOT IN ('', 'alas'))
            )
        """, (alas.REDAWN_PASSWORD_KEY, DEFAULT)).fetchone()
        return bool(row[0])


def skip() -> None:
    # Acknowledging the wizard never promotes an old provider or credential.
    storage.set_setting("alas_setup_skipped", "true")


def connect(url: str | None, *, webui_password=alas.UNSET) -> dict:
    """Verify the selected WebUI before publishing a complete connection."""
    if not isinstance(url, str) or not url.strip():
        return {"state": "invalid_url"}
    try:
        alas.save_settings({"mode": "redawn", "enabled": True, "base_url": url,
                            alas.WEBUI_PASSWORD_FIELD: webui_password})
    except alas.ConnectionCheckError as exc:
        return {"state": exc.state}
    return {"state": "connected"}
