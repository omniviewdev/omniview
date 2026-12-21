#!/usr/bin/env bash
# The scripted part of the AC1 smoke (docs/agents/ac1-smoke.md, steps 1 to 3 and 8). It talks to a running relay with curl and jq and
# prints what it finds. It makes no change: it only reads. It was written for the relay as merged and has not been run against a real build;
# see ac1-smoke.md for what was not run.
#
#   RELAY_URL     the relay's endpoint, for example http://127.0.0.1:PORT/mcp
#   RELAY_TOKEN   the relay credential (bearer token)
#   PLUGIN        the id of a plugin that has connections, for example the one of your cluster plugin
#   CONNECTION    the id of one of its connections (optional: the first listed is used)
#   RESOURCE_TYPE a resource type of that plugin whose tools you want first (optional)
set -euo pipefail

: "${RELAY_URL:?set RELAY_URL to the relay endpoint}"
: "${RELAY_TOKEN:?set RELAY_TOKEN to the relay credential}"
: "${PLUGIN:?set PLUGIN to a plugin id}"

PROTOCOL="2025-06-18"
SESSION=""
HEADERS="$(mktemp)"
trap 'rm -f "$HEADERS"' EXIT

# send POSTs one JSON-RPC message to the relay and prints each JSON value of the answer, whether the relay answered with JSON or with an event stream.
send() {
	local body="$1"
	local -a extra=()
	if [ -n "$SESSION" ]; then
		extra+=(-H "Mcp-Session-Id: $SESSION" -H "MCP-Protocol-Version: $PROTOCOL")
	fi
	curl -sS -D "$HEADERS" -X POST "$RELAY_URL" \
		-H "Authorization: Bearer $RELAY_TOKEN" \
		-H 'Content-Type: application/json' \
		-H 'Accept: application/json, text/event-stream' \
		${extra[@]+"${extra[@]}"} --data "$body" | sed -n -e 's/^data: //p' -e '/^{/p'
}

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
while IFS= read -r form; do
	form="${form//<plugin>/$PLUGIN}"
	case "$form" in *"<"*) continue ;; esac
	if [ "${form%\*}" != "$form" ]; then
		prefix="${form%\*}"
		printf '%s\n' "$tools" | grep -q "^$prefix" || { echo "NOT LISTED: $form"; missing=1; }
	else
		printf '%s\n' "$tools" | grep -qx "$form" || { echo "NOT LISTED: $form"; missing=1; }
	fi
done < <(printf '%s' "$instructions" | grep -o '`\(omniview\|<plugin>\)_[^`]*`' | tr -d '`')
[ "$missing" = 0 ] && echo "-- every tool name in the instructions is listed" || echo "-- a name in the instructions is not a listed tool"

echo "== 2. ${PLUGIN}_list_connections"
reply="$(call_tool "${PLUGIN}_list_connections" '{}' 3)"
text="$(printf '%s' "$reply" | jq -r '.result.content[0].text')"
envelope_ok "$text" && echo "-- the text is one envelope" || echo "-- THE TEXT IS NOT ONE ENVELOPE"
printf '%s' "$reply" | jq '{isError: .result.isError, provenance: .result._meta, connections: [.result.structuredContent.connections[] | {id, name}]}'
CONNECTION="${CONNECTION:-$(printf '%s' "$reply" | jq -r '.result.structuredContent.connections[0].id')}"

echo "== 3. ${PLUGIN}_resource_discover, catalog"
catalog="$(call_tool "${PLUGIN}_resource_discover" "$(jq -cn --arg c "$CONNECTION" '{connection_id:$c,operation:"catalog",arguments:{}}')" 4)"
printf '%s' "$catalog" | jq '{bytes: (.result | tostring | length), tools: (.result.structuredContent.tools | length), cut: .result.structuredContent.cut}'
if [ -n "${RESOURCE_TYPE:-}" ]; then
	typed="$(call_tool "${PLUGIN}_resource_discover" "$(jq -cn --arg c "$CONNECTION" --arg t "$RESOURCE_TYPE" \
		'{connection_id:$c,operation:"catalog",resource_type:$t,arguments:{}}')" 5)"
	printf '%s' "$typed" | jq '{bytes: (.result | tostring | length), first: [.result.structuredContent.tools[:3][] | {name, resource_type}], cut: .result.structuredContent.cut}'
fi

echo "== 8. a request with no session: server/discover, the newest text"
discovered="$(curl -sS -X POST "$RELAY_URL" \
	-H "Authorization: Bearer $RELAY_TOKEN" \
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
