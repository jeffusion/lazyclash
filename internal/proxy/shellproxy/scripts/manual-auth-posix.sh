    local __lc_int=''
    if [ -n "${BASH_VERSION-}" ]; then
        __lc_int=$(builtin trap -p INT)
        builtin trap ':' INT
    fi
    __lc_http=$(
@AUTH_READ@
    ) || __lc_http=''
    if [ -n "${BASH_VERSION-}" ]; then builtin eval "${__lc_int:-trap - INT}"; fi
    [ -n "$__lc_http" ] || return 0
    if ! printf '%s\n' "$__lc_http" | LC_ALL=C grep -Eq @AUTH_PATTERN@; then
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return 0
    fi
