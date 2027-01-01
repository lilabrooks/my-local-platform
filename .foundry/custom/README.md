# Foundry customization overrides

This folder is yours — the installer never modifies it.

- `config.toml` / `config.user.toml` — central-config overrides (agent roster,
 module settings). Merged over the installer-owned `.foundry/config*.toml`.
- `<skill-name>.toml` — team overrides for one skill (committed to git).
- `<skill-name>.user.toml` — personal overrides (gitignored).

Override files are SPARSE: include only the fields you're changing. Resolution
runs `.foundry/scripts/resolve-customization.mjs` (three-layer per-skill merge)
and `.foundry/scripts/resolve-config.mjs` (four-layer central config merge).
