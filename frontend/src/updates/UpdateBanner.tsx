import { useEffect, useRef, useState } from "react";
import { Markdown } from "../lib/markdown";
import type { useUpdates } from "./useUpdates";

type Updates = ReturnType<typeof useUpdates>;

const STAGE_LABEL: Record<string, string> = {
  downloading: "Downloading",
  verifying: "Checking the download",
  installing: "Installing",
  restarting: "Restarting",
};

/** The bar at the top of the window when a newer version is out. */
export function UpdateBanner({ updates }: { updates: Updates }) {
  const { status, progress } = updates;
  const [laterOpen, setLaterOpen] = useState(false);
  const [notesOpen, setNotesOpen] = useState(false);
  const laterRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!laterOpen) return;
    const close = (event: MouseEvent) => {
      if (!laterRef.current?.contains(event.target as Node)) setLaterOpen(false);
    };
    const onKey = (event: KeyboardEvent) => event.key === "Escape" && setLaterOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", onKey);
    };
  }, [laterOpen]);

  const installing = progress !== null && progress.stage !== "error";
  if (!status || !(status.show || progress)) return null;

  const later = (action: () => void) => {
    setLaterOpen(false);
    action();
  };

  return (
    <div className="update-banner" role="status" aria-live="polite">
      <div className="update-banner-main">
        <div className="update-banner-text">
          <strong>Tinier Todo {status.latest} is available</strong>
          <span className="update-banner-sub">You have {status.current}.</span>
          {status.notes && !installing && (
            <button type="button" className="update-link" onClick={() => setNotesOpen((open) => !open)}>
              {notesOpen ? "Hide what's new" : "What's new"}
            </button>
          )}
        </div>

        {installing && progress && (
          <div className="update-progress" aria-label="Update progress">
            <span>
              {STAGE_LABEL[progress.stage]}
              {progress.stage === "downloading" ? ` ${Math.round(progress.percent)}%` : "…"}
            </span>
            <div className="update-progress-track">
              <div className="update-progress-bar" style={{ width: `${progress.percent}%` }} />
            </div>
          </div>
        )}

        {!installing && (
          <div className="update-banner-actions">
            {status.canInstall ? (
              <button type="button" className="update-primary" onClick={() => void updates.install()}>
                Update now
              </button>
            ) : (
              <button type="button" className="update-primary" onClick={updates.openPage} title={status.reason}>
                Download
              </button>
            )}
            <div className="update-later" ref={laterRef}>
              <button
                type="button"
                className="update-secondary"
                aria-haspopup="menu"
                aria-expanded={laterOpen}
                onClick={() => setLaterOpen((open) => !open)}
              >
                Later ▾
              </button>
              {laterOpen && (
                <div className="tools-menu-dropdown update-later-menu" role="menu">
                  <button type="button" role="menuitem" className="tools-menu-item" onClick={() => later(() => void updates.snooze(1))}>
                    Remind me tomorrow
                  </button>
                  <button type="button" role="menuitem" className="tools-menu-item" onClick={() => later(() => void updates.snooze(7))}>
                    Remind me in a week
                  </button>
                  <button type="button" role="menuitem" className="tools-menu-item" onClick={() => later(() => void updates.skip())}>
                    Skip this version
                  </button>
                  <button type="button" role="menuitem" className="tools-menu-item" onClick={() => later(() => void updates.setChecks(false))}>
                    Stop checking for updates
                  </button>
                </div>
              )}
            </div>
          </div>
        )}
      </div>

      {!status.canInstall && !installing && status.reason && (
        <div className="update-banner-note">{status.reason}</div>
      )}

      {progress?.stage === "error" && (
        <div className="update-banner-error" role="alert">
          <span>Couldn't update: {progress.error}</span>
          <button type="button" className="update-link" onClick={() => void updates.install()}>
            Try again
          </button>
          <button type="button" className="update-link" onClick={updates.openPage}>
            Download it instead
          </button>
          <button type="button" className="update-link" onClick={updates.dismissError}>
            Dismiss
          </button>
        </div>
      )}

      {notesOpen && status.notes && !installing && (
        <div className="update-notes">
          <Markdown text={status.notes} />
        </div>
      )}
    </div>
  );
}
