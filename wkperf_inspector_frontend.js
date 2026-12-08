(() => {
    "use strict";

    // This script runs only in WebKit's own Inspector frontend, before its
    // scripts load. The inspected Omniview page never receives it.
    const output = window.webkit.messageHandlers.omniviewWKPerfInspector;
    const profilingCommands = new Set([
        "Page.enable",
        "Timeline.enable", "Timeline.start", "Timeline.stop",
        "ScriptProfiler.startTracking", "ScriptProfiler.stopTracking",
        "CPUProfiler.startTracking", "CPUProfiler.stopTracking",
        "Memory.enable", "Memory.startTracking", "Memory.stopTracking",
    ]);
    if (typeof omniviewWKPerfAllowScript !== "undefined" && omniviewWKPerfAllowScript) {
        profilingCommands.add("Runtime.evaluate");
        profilingCommands.add("Runtime.awaitPromise");
    }
    const captureDomains = new Set(["Timeline", "ScriptProfiler", "CPUProfiler", "Memory"]);
    const livePages = new Set;
    const pending = new Map;
    let nextID = -1; // The stock frontend allocates positive IDs.

    function emit(message) {
        output.postMessage(JSON.stringify(message));
    }

    function isCaptureEvent(method) {
        return typeof method === "string" && captureDomains.has(method.slice(0, method.indexOf(".")));
    }

    function captureResponse(message, targetID, wrap) {
        if (!(message.id < 0))
            return false;
        const request = pending.get(message.id);
        if (request && request.targetID === targetID) {
            pending.delete(message.id);
            if (message.error && request.innerID !== undefined)
                pending.delete(request.innerID);
            emit(wrap({...message, id: request.clientID}));
        }
        return true;
    }

    function capture(message) {
        if (captureResponse(message, undefined, response => response))
            return true;

        switch (message.method) {
        case "Target.targetCreated": {
            const info = message.params.targetInfo;
            if (info.type === "page" && !info.isProvisional)
                livePages.add(info.targetId);
            emit(message);
            break;
        }
        case "Target.targetDestroyed":
            livePages.delete(message.params.targetId);
            emit(message);
            break;
        case "Target.didCommitProvisionalTarget":
            if (livePages.delete(message.params.oldTargetId))
                livePages.add(message.params.newTargetId);
            emit(message);
            break;
        case "Target.dispatchMessageFromTarget": {
            const {targetId, message: data} = message.params;
            if (!livePages.has(targetId))
                break;
            const inner = JSON.parse(data);
            if (captureResponse(inner, targetId, response => ({...message, params: {targetId, message: JSON.stringify(response)}})))
                return true;
            if (isCaptureEvent(inner.method)) {
                emit(message);
                return true;
            }
            break;
        }
        default:
            if (isCaptureEvent(message.method)) {
                emit(message);
                return true;
            }
        }
        return false;
    }

    Object.defineProperty(window, "InspectorFrontendAPI", {
        configurable: true,
        set(api) {
            const dispatch = api.dispatchMessageAsync;
            if (typeof dispatch !== "function")
                throw new Error("WebKit Inspector frontend dispatch is unavailable");
            api.dispatchMessageAsync = function (wireMessage) {
                const message = typeof wireMessage === "string" ? JSON.parse(wireMessage) : wireMessage;
                // Keep the Inspector frontend's own command stream intact,
                // but do not let its Timeline UI manage a recorder's capture.
                if (!capture(message))
                    return dispatch.call(this, wireMessage);
            };
            Object.defineProperty(window, "InspectorFrontendAPI", {value: api, writable: true, configurable: true});
            window.omniviewWKPerfSendToBackend = send;
        },
    });

    function route(request, targetID) {
        if (!request || !Number.isSafeInteger(request.id) || request.id <= 0 || !profilingCommands.has(request.method))
            throw new Error("Only WKPerf profiling commands are supported");
        const id = nextID--;
        pending.set(id, {clientID: request.id, targetID});
        return {id, method: request.method, params: request.params};
    }

    function send(data) {
        const request = JSON.parse(data);
        if (request?.method !== "Target.sendMessageToTarget") {
            InspectorFrontendHost.sendMessageToBackend(JSON.stringify(route(request)));
            return;
        }
        const {targetId, message} = request.params;
        if (!Number.isSafeInteger(request.id) || request.id <= 0 || !livePages.has(targetId))
            throw new Error("WebKit page target is no longer available");
        const inner = route(JSON.parse(message), targetId);
        const id = nextID--;
        pending.set(id, {clientID: request.id, innerID: inner.id});
        InspectorFrontendHost.sendMessageToBackend(JSON.stringify({
            id,
            method: request.method,
            params: {targetId, message: JSON.stringify(inner)},
        }));
    }
})();
