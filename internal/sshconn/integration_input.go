package sshconn

// This runs before the cwd encoder temporarily selects LC_ALL=C. It inspects
// the actual interactive environment after user profiles, not an exec channel.
const inputEnvironmentFunction = `__octays_input_report() {
    [[ -n '__OCTAYS_INPUT_TOKEN__' ]] || return 0
    local _octays_input_now="${LC_ALL-}|${LC_CTYPE-}|${LANG-}"
    local _octays_input_map _octays_input_try _octays_input_count
    if [[ ${_octays_input_key-} != "$_octays_input_now" || -z ${_octays_input_charset-} ]]; then
        _octays_input_key=$_octays_input_now
        _octays_input_charset=unknown
        _octays_input_locale=
        if command -v locale >/dev/null 2>&1; then
            _octays_input_map=$({ LC_ALL="${LC_ALL-}" LC_CTYPE="${LC_CTYPE-}" LANG="${LANG-}" command locale charmap; } 2>/dev/null) || _octays_input_map=
            case $_octays_input_map in
                UTF-8|UTF8|utf-8|utf8) _octays_input_charset=utf8 ;;
                '') ;;
                *) _octays_input_charset=other ;;
            esac
            if [[ $_octays_input_charset != utf8 ]]; then
                _octays_input_count=0
                for _octays_input_try in C.UTF-8 C.utf8 en_US.UTF-8 en_US.utf8 $(command locale -a 2>/dev/null); do
                    (( ++_octays_input_count ))
                    (( _octays_input_count <= 64 )) || break
                    case $_octays_input_try in
                        ''|*[!a-zA-Z0-9_.@-]*) continue ;;
                    esac
                    (( ${#_octays_input_try} <= 128 )) || continue
                    _octays_input_map=$({ LC_ALL="$_octays_input_try" command locale charmap; } 2>/dev/null) || continue
                    case $_octays_input_map in
                        UTF-8|UTF8|utf-8|utf8) _octays_input_locale=$_octays_input_try; break ;;
                    esac
                done
            fi
        fi
    fi
    printf '\033]777;octays-input;__OCTAYS_INPUT_TOKEN__;%s;%s\007' "$_octays_input_charset" "$_octays_input_locale"
}
`
