    local name old last present
    if [ "${__lc_manual_pid:-}" != "$$" ]; then
        for name in no_proxy NO_PROXY; do
            eval "__lc_present_$name=\${$name+x} __lc_old_$name=\${$name-}"
            if printenv "$name" >/dev/null; then eval "__lc_exported_$name=1"; else eval "__lc_exported_$name=0"; fi
        done
    fi
    remaining="$__lc_old_no_proxy,$__lc_old_NO_PROXY"
    export LAZYCLASH_SHELL_BYPASS_BASE="manual:$$|$remaining"
# EXPORT
    for name in no_proxy NO_PROXY; do
        if [ "${__lc_manual_pid:-}" = "$$" ]; then
            eval "present=\${$name+x} old=\${$name-} last=\${__lc_last_$name}"
            [ "$present:$old" = "x:$last" ] && printenv "$name" >/dev/null || continue
        fi
        export "$name=$bypass"
        eval "__lc_last_$name=\$bypass"
    done
    __lc_manual_pid=$$
# CLOSE
{
__lc_manual_close() {
    (unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY) 2>/dev/null || {
        printf '%s\n' 'Read-only proxy variables. Environment unchanged.' >&2
        return 1
    }
    unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
    [ "${__lc_manual_pid:-}" = "$$" ] || return 0
    local name current present last old exported
    for name in no_proxy NO_PROXY; do
        eval "current=\${$name-} present=\${$name+x} last=\${__lc_last_$name}"
        if [ "$present:$current" = "x:$last" ] && printenv "$name" >/dev/null && (unset "$name") 2>/dev/null; then
            eval "present=\${__lc_present_$name} old=\${__lc_old_$name} exported=\${__lc_exported_$name}"
            unset "$name"
            if [ "$present" = x ]; then
                eval "$name=\$old"
                if [ "$exported" = 1 ]; then export "$name"; fi
            fi
        fi
        unset "__lc_present_$name" "__lc_old_$name" "__lc_exported_$name" "__lc_last_$name"
    done
    unset __lc_manual_pid LAZYCLASH_SHELL_BYPASS_BASE
}
case $- in
    *x*a*|*a*x*) set +ax; __lc_manual_close; set -ax ;;
    *x*) set +x; __lc_manual_close; set -x ;;
    *a*) set +a; __lc_manual_close; set -a ;;
    *) __lc_manual_close ;;
esac
unset -f __lc_manual_close
}
