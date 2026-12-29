# Managed by lazyclash. Source this file; do not execute it.
[[ -o interactive ]] || return 0

__lazyclash_writable() {
    case ${parameters[$1]-scalar} in scalar|scalar-export) return 0 ;; *) return 1 ;; esac
}
__lazyclash_snapshot() {
    local __lc_name __lc_i=1
    for __lc_name in no_proxy NO_PROXY; do
        __lazyclash_old_present[__lc_i]=${+parameters[$__lc_name]}
        __lazyclash_old_values[__lc_i]=${(P)__lc_name-}
        __lazyclash_old_exported[__lc_i]=${parameters[$__lc_name]-}
        # 'export name' and 'export name=""' look alike in parameters.
        # Only the second one has a value visible to child processes.
        if [[ ${parameters[$__lc_name]-} == scalar-export && -z ${(P)__lc_name} ]] &&
            (( $+commands[printenv] )) && ! command printenv "$__lc_name" >/dev/null; then
            __lazyclash_old_present[__lc_i]=0
        fi
        (( __lc_i++ ))
    done
    return 0
}
__lazyclash_restore() {
    if [[ ${__lazyclash_old_present[$2]} == 0 ]]; then
        unset "$1" || return 1
        if [[ ${__lazyclash_old_exported[$2]} == scalar-export ]]; then typeset -gx "$1"; fi
        return
    fi
    typeset -g "$1=${__lazyclash_old_values[$2]}" || return 1
    if [[ ${__lazyclash_old_exported[$2]} == scalar-export ]]; then typeset -gx "$1"; else typeset -g +x "$1"; fi
}
__lazyclash_matches() {
    local key=$1
    [[ ${parameters[$key]-} == scalar-export && ${(P)key} == "$2" ]]
}

@LAZYCLASH_SYNC@
__lazyclash_sync() {
    emulate -L zsh
    unsetopt xtrace
    __lazyclash_process 1
}
__lazyclash_precmd() { __lazyclash_sync; return 0; }
__lazyclash_cleanup() {
    if [[ -n ${__lazyclash_dir:-} ]]; then
        command rm -f -- "$__lazyclash_dir/request" "$__lazyclash_dir/ack" "$__lazyclash_dir/owner.json" "$__lazyclash_dir/endpoint"
        command rmdir -- "$__lazyclash_dir" 2>/dev/null || :
    fi
    return 0
}

# Keep the caller's options, including allexport and ksharrays, local to it.
() {
    emulate -L zsh
    if [[ ${parameters[precmd_functions]-} == *readonly* || ${parameters[zshexit_functions]-} == *readonly* ]]; then return 1; fi
    if [[ ${__lazyclash_pid:-} != $$ || -z ${__lazyclash_dir:-} ]]; then
        typeset -g __lazyclash_pid=$$
        typeset -g __lazyclash_attachment=$(@LAZYCLASH_EXECUTABLE@ __shell _attach --shell zsh --pid "$__lazyclash_pid") || return 1
        typeset -g __lazyclash_session=${__lazyclash_attachment%%$'\n'*}
        __lazyclash_attachment=${__lazyclash_attachment#*$'\n'}
        typeset -g __lazyclash_dir=${__lazyclash_attachment%%$'\n'*}
        typeset -g __lazyclash_endpoint=${__lazyclash_attachment#*$'\n'}
        unset __lazyclash_attachment
        [[ -n $__lazyclash_session && -d $__lazyclash_dir && -n $__lazyclash_endpoint ]] || return 1
        unset LAZYCLASH_SHELL_BYPASS_BASE
        typeset -g __lazyclash_processed='' __lazyclash_applied=0 __lazyclash_port=0 __lazyclash_revision=''
        typeset -ga __lazyclash_names=(no_proxy NO_PROXY http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY)
        typeset -ga __lazyclash_old_values __lazyclash_old_present __lazyclash_old_exported
    fi
    autoload -Uz add-zsh-hook
    add-zsh-hook precmd __lazyclash_precmd || return 1
    add-zsh-hook zshexit __lazyclash_cleanup || return 1
    export LAZYCLASH_SHELL_SESSION="$__lazyclash_pid:$__lazyclash_session"
    __lazyclash_sync
    if [[ -n ${__lazyclash_revision:-} ]]; then @LAZYCLASH_EXECUTABLE@ __shell _finalize --session "$__lazyclash_session" || :; fi
    return 0
}
