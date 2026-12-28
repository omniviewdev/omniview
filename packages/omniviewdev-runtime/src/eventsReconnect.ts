// The page's events connection, in server mode (a page the host serves to a browser). The host's events reach the page on one WebSocket, /wails/events, which the script the Wails runtime loads (/wails/custom.js, a constant of Wails' own
// server) opens and, when it drops, opens again after a second. Nothing is replayed to the new socket: an event that was told while it was down is lost to the page for good, and nothing in the runtime says when the socket is back.
//
// WHERE THE FACT IS STATED, AND WHERE IT STOPS. The host cannot say it: Wails accepts the socket inside its own route (`WebSocketBroadcaster.ServeHTTP` and `register`, pkg/application/websocket_server.go), ahead of the asset
// server and every middleware the host has, and it fires no callback, emits no event and writes no first frame; the host only looks a page's socket up (`application.GetBrowserWindow`). So the page notices its own socket: the
// constructor is wrapped in a Proxy while somebody listens, and `open` and `close` listeners are added to the sockets whose URL path is exactly the events path. If Wails ever states the fact (a callback or an event from `register`), this
// module becomes a subscription to that event and the wrapper is deleted.
//
// WHAT THE WRAPPER DOES NOT DO. `construct` returns the REAL instance, made by the native constructor for whoever asked (`newTarget` is passed through, so a subclass makes an instance of itself): the instance, its prototype
// (`WebSocket.prototype` is the native one), the statics, `instanceof` and subclassing are the native ones, and a socket that is not the events socket gets nothing added. It is installed at most once, only while a listener is
// subscribed, and the native constructor is put back when the last one goes (unless something else has replaced it meanwhile: that is left alone). A native window has no such socket (its events come over the native bridge): there
// the signal never fires. A listener that subscribes before the page's first connection hears that connection too.
//
// WHAT IS KNOWN OF A SOCKET THE WRAPPER NEVER SAW. The socket the runtime opens at load is made before anything listens, as a rule, and a page that asks later has no way to tell whether that socket is open: the wrapper has not seen it. That is
// not the same as a socket that is down, and `observeLink` says so (`unknown`), where `observeTransport` takes a connection it did not see for one that is not there, since what it is asked for is whether an authority may rest on it.

const EVENTS_PATH = '/wails/events';

/** The parts of the page this needs: a scope is the page's global object, or a stand-in for one. */
export type EventsScope = {
  WebSocket?: typeof WebSocket | undefined;
  readonly location?: { readonly href: string } | undefined;
};

/**
 * What the page knows of its events connection. `up`: it saw an events socket open and has not seen it close. `down`: it saw one made that is not open, or that closed. `unknown`: it saw none, which is the case of a page whose first
 * socket was made before anything listened; the first socket that is made after that is a connection that came back, and says `down` until it opens.
 */
export type EventsLink = 'up' | 'down' | 'unknown';

export type EventsReconnect = {
  /** Calls `listener` each time an events socket opens. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly observeTransport: (listener: (connected: boolean) => void) => () => void;
  /** Calls `listener` with what the page knows of its events connection now, and each time that changes. Answers the function that stops it. */
  readonly observeLink: (listener: (link: EventsLink) => void) => () => void;
};

function isEventsSocket(url: unknown, base: string | undefined): boolean {
  try {
    return new URL(String(url), base).pathname === EVENTS_PATH;
  } catch {
    return false;
  }
}

/** The signal over a scope. */
export function createEventsReconnect(scope: EventsScope): EventsReconnect {
  // The sockets that already carry this signal's listener: a constructor that this signal has wrapped twice (something replaced ours, and the next subscriber wrapped again) adds one listener to a socket and tells once. Another signal on
  // the same scope keeps a set of its own, and hears the socket too.
  const listened = new WeakSet<object>();
  const listeners = new Set<() => void>();
  const transport = new Set<(connected: boolean) => void>();
  const links = new Set<(link: EventsLink) => void>();
  let active: WebSocket | undefined;
  // Whether an events socket was made while the wrapper was installed: what tells a connection that dropped from one that was never seen.
  let seen = false;
  let heard: EventsLink = 'unknown';
  let native: typeof WebSocket | undefined;
  let wrapper: typeof WebSocket | undefined;

  const linkNow = (): EventsLink => {
    if (active !== undefined) {
      return 'up';
    }

    return seen ? 'down' : 'unknown';
  };

  const moved = (): void => {
    const now = linkNow();
    if (now !== heard) {
      heard = now;
      for (const listener of [...links]) {
        listener(now);
      }
    }
  };

  const tell = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const install = (): void => {
    const current = scope.WebSocket;
    if (wrapper !== undefined || current === undefined) {
      return;
    }

    const observed: typeof WebSocket = new Proxy(current, {
      construct: (target, args: unknown[], newTarget) => {
        // The real instance, made as the native constructor makes it for whoever asked; the socket that is returned is never one of ours.
        const socket = Reflect.construct(
          target,
          args,
          newTarget === observed ? target : newTarget,
        ) as WebSocket;
        if (!listened.has(socket) && isEventsSocket(args[0], scope.location?.href)) {
          listened.add(socket);
          seen = true;
          socket.addEventListener(
            'open',
            () => {
              active = socket;
              // Those who came back with the connection are told first, as they were before the link was kept: what they do then sees the connection as it was.
              tell();
              for (const notify of [...transport]) {
                notify(true);
              }

              moved();
            },
            { once: true },
          );
          socket.addEventListener(
            'close',
            () => {
              if (active === socket) {
                active = undefined;
                for (const notify of [...transport]) {
                  notify(false);
                }
              }

              moved();
            },
            { once: true },
          );
          moved();
        }

        return socket;
      },
    });
    native = current;
    wrapper = observed;
    scope.WebSocket = observed;
  };

  const uninstall = (): void => {
    // The native constructor goes back only over our own wrapper: a constructor that something else has put in its place is left alone. Either way this wrapper is no longer ours to rely on, so the next subscriber installs again (and a
    // socket that two wrappers see is listened to once). Nothing is seen from here on, so what was known is forgotten.
    if (wrapper !== undefined && native !== undefined && scope.WebSocket === wrapper) {
      scope.WebSocket = native;
    }

    wrapper = undefined;
    native = undefined;
    active = undefined;
    seen = false;
    heard = 'unknown';
  };

  const idle = (): boolean => !listeners.size && !transport.size && !links.size;

  return {
    subscribe: (listener) => {
      install();
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
        if (idle()) uninstall();
      };
    },
    observeTransport: (listener) => {
      install();
      transport.add(listener);
      listener(active?.readyState === 1);
      return () => {
        transport.delete(listener);
        if (idle()) uninstall();
      };
    },
    observeLink: (listener) => {
      install();
      links.add(listener);
      listener(linkNow());
      return () => {
        links.delete(listener);
        if (idle()) uninstall();
      };
    },
  };
}

const page = createEventsReconnect(globalThis);

/** Calls `listener` each time an events socket of the page opens, which after the first is when the connection came back. Answers the function that stops it. */
export function onEventsReconnect(listener: () => void): () => void {
  return page.subscribe(listener);
}

/** Browser event gaps revoke authority immediately. An unobserved socket never proves connectivity. */
export const observeEventsTransport = page.observeTransport;

/** What the page knows of its events connection, and when that changes: a socket that was not seen is `unknown`, and is not taken for one that is down. */
export const observeEventsLink = page.observeLink;
