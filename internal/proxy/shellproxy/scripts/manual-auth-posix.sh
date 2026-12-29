    __lc_http=$(
@AUTH_READ@
    ) || return 0
    [ -n "$__lc_http" ] || return 0
    if ! printf '%s\n' "$__lc_http" | LC_ALL=C grep -Eq @AUTH_PATTERN@; then
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return 0
    fi
