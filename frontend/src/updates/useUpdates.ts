import { useCallback, useEffect, useRef, useState } from "react";
import {
  CheckForUpdate,
  GetUpdateStatus,
  InstallUpdate,
  OpenUpdatePage,
  SetUpdateChecks,
  SkipUpdate,
  SnoozeUpdate,
} from "../../wailsjs/go/main/App";
import { main } from "../../wailsjs/go/models";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { errorMessage } from "../voice/useVoiceInput";

export type UpdateProgress = {
  stage: "downloading" | "verifying" | "installing" | "restarting" | "error";
  percent: number;
  error: string;
};

type Notify = (message: string, tone?: "info" | "error") => void;

/**
 * The state of update checks: what the backend knows, the progress of an
 * install in flight, and the things the banner and Settings can do.
 */
export function useUpdates(notify: Notify) {
  const [status, setStatus] = useState<main.UpdateStatus | null>(null);
  const [progress, setProgress] = useState<UpdateProgress | null>(null);
  const notifyRef = useRef(notify);
  notifyRef.current = notify;

  useEffect(() => {
    GetUpdateStatus()
      .then(setStatus)
      .catch(() => undefined);
    const offStatus = EventsOn("updateStatus", (next: main.UpdateStatus) => setStatus(next));
    const offProgress = EventsOn("updateProgress", (next: UpdateProgress) => setProgress(next));
    return () => {
      offStatus();
      offProgress();
    };
  }, []);

  const run = useCallback(async (action: () => Promise<main.UpdateStatus>) => {
    try {
      setStatus(await action());
    } catch (error) {
      notifyRef.current(errorMessage(error), "error");
    }
  }, []);

  const install = useCallback(async () => {
    setProgress({ stage: "downloading", percent: 0, error: "" });
    try {
      await InstallUpdate();
    } catch (error) {
      setProgress({ stage: "error", percent: 0, error: errorMessage(error) });
    }
  }, []);

  /** Asks GitHub now and says what it found. */
  const checkNow = useCallback(async () => {
    try {
      const next = await CheckForUpdate();
      setStatus(next);
      if (next.devBuild) notifyRef.current("Update checks are off in development builds.");
      else if (next.available) notifyRef.current(`Tinier Todo ${next.latest} is available.`);
      else notifyRef.current(`You're up to date (version ${next.current}).`);
    } catch (error) {
      notifyRef.current(errorMessage(error), "error");
    }
  }, []);

  return {
    status,
    progress,
    install,
    checkNow,
    dismissError: () => setProgress(null),
    snooze: (days: number) => run(() => SnoozeUpdate(days)),
    skip: () => run(() => SkipUpdate()),
    setChecks: (enabled: boolean) => run(() => SetUpdateChecks(enabled)),
    openPage: () => void OpenUpdatePage(),
  };
}
