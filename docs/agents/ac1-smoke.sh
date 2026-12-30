#!/usr/bin/env bash
# The scripted part of the AC1 smoke (docs/agents/ac1-smoke.md, steps 1 to 3 and 8). It talks to a running relay with curl and jq and prints
# what it finds. It was written for the relay as merged and has not been run against a real build; see ac1-smoke.md for what was not run.
#
# WHAT IT CAN CAUSE. It makes an MCP session (initialize, tools/list), calls <plugin>_list_connections, and calls <plugin>_resource_discover with
# the operation catalog for ONE connection that you name. Reading the catalog of a connection STARTS that connection if it is not started (the
# relay starts a connection before it reads its catalog), which uses the credentials that the connection holds, against the target that it names.
# If the relay's policy asks for confirmation of that call, the question is put to the person in the native window. The script calls no tool that
# changes a resource. Name a connection that you mean to start.
#
#   RELAY_URL     the relay's endpoint, for example http://127.0.0.1:PORT/mcp
#   PLUGIN        the id of a plugin that has connections
#   CONNECTION    the id of the connection to read (required; also --connection ID). There is no default: the first connection is never taken
#   RESOURCE_TYPE a resource type of that plugin whose tools you want first (optional)
#
# The relay credential is read from the terminal without echo. It is never an argument of a command, never in the environment of a child
# process, and not in shell history: curl reads it from a header file of mode 600 that a trap removes.
set -euo pipefail

while [ "$#" -gt 0 ]; do
	case "$1" in
	--connection)
		[ "$#" -ge 2 ] || { echo "--connection needs an id" >&2; exit 2; }
		CONNECTION="$2"
		shift 2
		;;
	*)
		echo "unknown argument: $1" >&2
		exit 2
		;;
	esac
done

: "${RELAY_URL:?set RELAY_URL to the relay endpoint}"
: "${PLUGIN:?set PLUGIN to a plugin id}"
if [ -z "${CONNECTION:-}" ]; then
	echo "refusing to run: name the connection to read with CONNECTION=<id> or --connection <id>." >&2
	echo "Reading a catalog starts the connection, so the script never picks one for you. Ask the plugin for its ids first." >&2
	exit 2
fi

PROTOCOL="2025-06-18"
SESSION=""
umask 077
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
AUTH="$WORK/auth"     # the Authorization header, mode 600
HEADERS="$WORK/headers" # the response headers of the last request
RAW="$WORK/raw"        # the response body of the last request, as it came

[ -r /dev/tty ] || { echo "no terminal to read the relay credential from" >&2; exit 2; }
IFS= read -rs -p "Relay credential (not shown): " token </dev/tty
echo >&2
[ -n "$token" ] || { echo "no credential given" >&2; exit 2; }
printf 'Authorization: Bearer %s\n' "$token" >"$AUTH" # printf is a builtin: the token is in no argument list
unset token

# send POSTs one JSON-RPC message to the relay, keeps the raw answer in $RAW, and prints each JSON value of it, whether the relay answered with JSON
# or with an event stream.
send() {
	local body="$1"
	local -a extra=()
	if [ -n "$SESSION" ]; then
		extra+=(-H "Mcp-Session-Id: $SESSION" -H "MCP-Protocol-Version: $PROTOCOL")
	fi
	curl -sS -D "$HEADERS" -o "$RAW" -X POST "$RELAY_URL" \
		-H @"$AUTH" \
		-H 'Content-Type: application/json' \
		-H 'Accept: application/json, text/event-stream' \
		${extra[@]+"${extra[@]}"} --data "$body"
	sed -n -e 's/^data: //p' -e '/^{/p' "$RAW"
}

raw_bytes() { wc -c <"$RAW" | tr -d ' '; }

call_tool() {
	local name="$1" arguments="$2" id="$3"
	send "$(jq -cn --arg name "$name" --argjson arguments "$arguments" --argjson id "$id" \
		'{jsonrpc:"2.0",id:$id,method:"tools/call",params:{name:$name,arguments:$arguments}}')"
}

envelope_ok() { # text: exactly one omniview-data envelope
	local text="$1"
	[ "$(printf '%s' "$text" | grep -c '^<omniview-data ')" = 1 ] &&
		[ "$(printf '%s' "$text" | grep -c '^</omniview-data>$')" = 1 ] &&
		[ "$(printf '%s' "$text" | head -c 14)" = '<omniview-data' ]
}

echo "== 1. initialize and the instructions"
initialized="$(send "$(jq -cn --arg v "$PROTOCOL" \
	'{jsonrpc:"2.0",id:1,method:"initialize",params:{protocolVersion:$v,capabilities:{},clientInfo:{name:"ac1-smoke",version:"0"}}}')")"
SESSION="$(awk -F': ' 'tolower($1)=="mcp-session-id"{gsub(/\r/,"",$2);print $2}' "$HEADERS")"
[ -n "$SESSION" ] || { echo "no Mcp-Session-Id in the answer to initialize"; exit 1; }
send '{"jsonrpc":"2.0","method":"notifications/initialized"}' >/dev/null
instructions="$(printf '%s' "$initialized" | jq -r '.result.instructions')"
printf '%s\n' "$instructions"

tools="$(send '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' | jq -r '.result.tools[].name')"
echo "-- the session lists $(printf '%s\n' "$tools" | wc -l | tr -d ' ') tools"
# Every name that the text gives in backticks, with <plugin> replaced; a form with another placeholder is skipped. A trailing * is a prefix.
missing=0
# shellcheck disable=SC2016 # the backticks are part of the pattern: the instructions write tool names in them
names_in_backticks='`\(omniview\|<plugin>\)_[^`]*`'
while IFS= read -r form; do
	form="${form//<plugin>/$PLUGIN}"
	case "$form" in *"<"*) continue ;; esac
	if [ "${form%\*}" != "$form" ]; then
		prefix="${form%\*}"
		grep -q "^$prefix" <<<"$tools" || { echo "NOT LISTED: $form"; missing=1; }
	else
		grep -qx "$form" <<<"$tools" || { echo "NOT LISTED: $form"; missing=1; }
	fi
done < <(printf '%s' "$instructions" | grep -o "$names_in_backticks" | tr -d '`')
[ "$missing" = 0 ] && echo "-- every tool name in the instructions is listed" || echo "-- a name in the instructions is not a listed tool"

echo "== 2. ${PLUGIN}_list_connections"
reply="$(call_tool "${PLUGIN}_list_connections" '{}' 3)"
text="$(printf '%s' "$reply" | jq -r '.result.content[0].text')"
envelope_ok "$text" && echo "-- the text is one envelope" || echo "-- THE TEXT IS NOT ONE ENVELOPE"
printf '%s' "$reply" | jq '{isError: .result.isError, provenance: .result._meta, connections: [.result.structuredContent.connections[] | {id, name}]}'
printf '%s' "$reply" | jq -e --arg c "$CONNECTION" '[.result.structuredContent.connections[].id] | index($c)' >/dev/null ||
	{ echo "the connection $CONNECTION is not one that the plugin lists: stopping before anything is started" >&2; exit 2; }

echo "== 3. ${PLUGIN}_resource_discover, catalog, connection $CONNECTION"
catalog="$(call_tool "${PLUGIN}_resource_discover" "$(jq -cn --arg c "$CONNECTION" '{connection_id:$c,operation:"catalog",arguments:{}}')" 4)"
echo "-- response body: $(raw_bytes) bytes as it came (the JSON-RPC message, with the framing of an event stream if there is one)"
printf '%s' "$catalog" | jq '{tools: (.result.structuredContent.tools | length), cut: .result.structuredContent.cut}'
if [ -n "${RESOURCE_TYPE:-}" ]; then
	typed="$(call_tool "${PLUGIN}_resource_discover" "$(jq -cn --arg c "$CONNECTION" --arg t "$RESOURCE_TYPE" \
		'{connection_id:$c,operation:"catalog",resource_type:$t,arguments:{}}')" 5)"
	echo "-- response body: $(raw_bytes) bytes as it came"
	printf '%s' "$typed" | jq '{first: [.result.structuredContent.tools[:3][] | {name, resource_type}], cut: .result.structuredContent.cut}'
fi

echo "== 8. a request with no session: server/discover, the newest text"
discovered="$(curl -sS -X POST "$RELAY_URL" \
	-H @"$AUTH" \
	-H 'Content-Type: application/json' \
	-H 'Accept: application/json, text/event-stream' \
	-H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: server/discover' \
	--data '{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"ac1-smoke","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}' |
	sed -n -e 's/^data: //p' -e '/^{/p' | jq -r '.result.instructions')"
if [ "$discovered" = "$instructions" ]; then
	echo "-- the newest text is the text of this session"
else
	echo "-- the newest text differs from this session's: the composed text changed since it started"
fi
