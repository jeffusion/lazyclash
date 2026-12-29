{
__lc_manual_update() {
@UPDATE@
}
__lc_manual_run() {
    local __lc_options=$- __lc_nocase=0
    if [ -n "${ZSH_VERSION-}" ]; then
        setopt localoptions
    elif [ -z "${BASH_VERSION-}" ]; then
        local -
    fi
    set +ax
    if [ -n "${BASH_VERSION-}" ] && shopt -q nocasematch 2>/dev/null; then
        shopt -u nocasematch
        __lc_nocase=1
    fi
    __lc_manual_update || :
    if [ "$__lc_nocase" = 1 ]; then shopt -s nocasematch; fi
    case $__lc_options in *a*) set -a ;; esac
    case $__lc_options in *x*) set -x ;; esac
}
__lc_manual_run
unset -f __lc_manual_update __lc_manual_run
}
