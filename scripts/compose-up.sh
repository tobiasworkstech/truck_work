#!/usr/bin/env sh
set -eu

config_file="${CONFIG_FILE:-config.yml}"
profiles=""

# Reads `<top_key>: { <field>: <value> }` style YAML — works for the
# observability + auth blocks without pulling in a YAML lib.
read_yaml_bool() {
  top="$1"
  field="$2"
  awk -v top="$top:" -v field="$field" '
    $1 == top { in_block = 1; next }
    in_block && /^[^[:space:]]/ { in_block = 0 }
    in_block {
      f = $1
      gsub(":", "", f)
      if (f == field) {
        v = $2
        gsub(/["'\''#]/, "", v)
        print v
        exit
      }
    }
  ' "$config_file"
}

# Two-level read for nested blocks like `auth.dev_login.enabled`.
# Walks until it sees the parent key, then the child block, then the
# field. Whitespace-tolerant.
read_yaml_nested_bool() {
  parent="$1"
  child="$2"
  field="$3"
  awk -v parent="$parent:" -v child="$child:" -v field="$field" '
    $1 == parent { in_parent = 1; next }
    in_parent && /^[^[:space:]]/ { in_parent = 0; in_child = 0 }
    in_parent && $1 == child { in_child = 1; next }
    in_child && /^[[:space:]]{0,2}[^[:space:]]/ && $1 != child {
      # leaving the child block (back to a sibling at the same indent)
      in_child = 0
    }
    in_child {
      f = $1
      gsub(":", "", f)
      if (f == field) {
        v = $2
        gsub(/["'\''#]/, "", v)
        print v
        exit
      }
    }
  ' "$config_file"
}

add_profile_if_enabled() {
  key="$1"
  profile="$2"
  value="$(read_yaml_bool observability "$key" || true)"
  case "$value" in
    true|TRUE|True|1|yes|YES|Yes)
      if [ -z "$profiles" ]; then
        profiles="$profile"
      else
        profiles="$profiles,$profile"
      fi
      ;;
  esac
}

# Dev login is off unless config.yml or the caller turns it on. An explicit
# DEV_LOGIN_ENABLED env from the caller overrides the YAML.
DEV_LOGIN_FROM_YAML="false"
AUTH_FROM_YAML="false"
if [ -f "$config_file" ]; then
  add_profile_if_enabled metrics metrics
  add_profile_if_enabled logs logs
  add_profile_if_enabled trace trace
  add_profile_if_enabled grafana grafana

  raw="$(read_yaml_nested_bool auth dev_login enabled || true)"
  case "$raw" in
    false|FALSE|False|0|no|NO|No) DEV_LOGIN_FROM_YAML="false" ;;
    true|TRUE|True|1|yes|YES|Yes) DEV_LOGIN_FROM_YAML="true" ;;
  esac

  raw_auth="$(read_yaml_bool auth enabled || true)"
  case "$raw_auth" in
    true|TRUE|True|1|yes|YES|Yes) AUTH_FROM_YAML="true" ;;
  esac
fi

# Caller env wins over YAML. Set explicit DEV_LOGIN_ENABLED=false in
# the shell to override even if config.yml says true.
export DEV_LOGIN_ENABLED="${DEV_LOGIN_ENABLED:-$DEV_LOGIN_FROM_YAML}"
export AUTH_ENABLED="${AUTH_ENABLED:-$AUTH_FROM_YAML}"

if [ -n "$profiles" ]; then
  COMPOSE_PROFILES="$profiles" docker compose "$@"
else
  docker compose "$@"
fi
