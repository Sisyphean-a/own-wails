import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { EventsOn } from "../wailsjs/runtime/runtime";
import * as api from "./api";
import type { Bootstrap, Fault, Snapshot } from "./api";
import { OperationSession } from "./operations";

interface Options {
  dirty: boolean;
  onBootstrap: (boot: Bootstrap) => void;
  beforeExit: () => Promise<unknown>;
  onError: (fault: Fault) => void;
}

export function useOperations(options: Options) {
  const [operations] = useState(() => new OperationSession(api));
  const state = useSyncExternalStore(operations.subscribe, operations.getState);
  const callbacks = useRef(options);
  callbacks.current = options;
  const mounted = useRef(false);

  useEffect(() => {
    let alive = true;
    mounted.current = true;
    const off: Array<() => void> = [];
    const report = (error: unknown) => callbacks.current.onError(api.fault(error));
    const unload = () => { void operations.releaseBrowser().catch(report); };
    window.addEventListener("pagehide", unload);
    void (async () => {
      try {
        const boot = await api.bootstrap();
        if (!alive) return;
        callbacks.current.onBootstrap(boot);
        off.push(EventsOn("remotesend:operation", (snapshot: Snapshot) => {
          if (alive) operations.accept(snapshot);
        }));
        off.push(EventsOn("remotesend:close", () => {
          if (operations.busy || callbacks.current.dirty)
            operations.setCloseDialog(true);
          else
            void callbacks.current.beforeExit().then(() => api.exit()).catch(report);
        }));
        off.push(EventsOn("remotesend:exit-error", (fault: Fault) => {
          if (alive) callbacks.current.onError(fault);
        }));
      } catch (error) {
        if (alive) report(error);
      }
    })();
    return () => {
      alive = false;
      mounted.current = false;
      off.forEach((unsubscribe) => unsubscribe());
      window.removeEventListener("pagehide", unload);
      // Rule: StrictMode 同轮重挂载不关闭会话；真实卸载仍要等待打开并释放连接。
      queueMicrotask(() => {
        if (!mounted.current) unload();
      });
    };
  }, [operations]);

  return { ...state, operations, snapshot: operations.snapshot, busy: operations.busy };
}
