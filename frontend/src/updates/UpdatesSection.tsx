import { useEffect, useState } from "react";
import { CheckForUpdate, GetUpdateStatus, SetUpdateChecks } from "../../wailsjs/go/main/App";
import { main } from "../../wailsjs/go/models";
import { errorMessage } from "../voice/useVoiceInput";

function when(iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** The "Updates" part of Settings. */
export function UpdatesSection() {
  const [status, setStatus] = useState<main.UpdateStatus | null>(null);
  const [checking, setChecking] = useState(false);
  const [feedback, setFeedback] = useState("");

  useEffect(() => {
    GetUpdateStatus()
      .then(setStatus)
      .catch(() => setFeedback("Couldn't load the update settings."));
  }, []);

  const toggle = async (enabled: boolean) => {
    try {
      setStatus(await SetUpdateChecks(enabled));
      setFeedback("");
    } catch (error) {
      setFeedback(`Couldn't save: ${errorMessage(error)}`);
    }
  };

  const check = async () => {
    setChecking(true);
    setFeedback("");
    try {
      setStatus(await CheckForUpdate());
    } catch (error) {
      setFeedback(errorMessage(error));
    } finally {
      setChecking(false);
    }
  };

  let summary = "";
  if (status?.devBuild) summary = "This is a development build, so it doesn't check for updates.";
  else if (status?.available) summary = `Version ${status.latest} is available (you have ${status.current}).`;
  else if (status?.lastChecked) summary = `You're up to date (version ${status.current}). Last checked ${when(status.lastChecked)}.`;
  else if (status) summary = `You have version ${status.current}.`;

  return (
    <div className="settings-section" data-testid="updates-section">
      <div className="mcp-toggle-row">
        <div>
          <div className="mcp-setting-label">Check for updates</div>
          <div className="mcp-setting-hint">
            About once a day, Tinier Todo asks GitHub whether a newer version has been released. That is one
            request to GitHub's public releases page; it sends no account, boards or personal details.
          </div>
        </div>
        <label className="mcp-toggle">
          <input
            type="checkbox"
            checked={Boolean(status?.enabled)}
            disabled={!status || status.devBuild}
            onChange={(e) => void toggle(e.target.checked)}
          />
          <span>{status?.enabled ? "On" : "Off"}</span>
        </label>
      </div>
      <div className="settings-row">
        <div className="mcp-setting-hint">{summary}</div>
        <button type="button" className="secondary-btn" disabled={checking || !status || status.devBuild} onClick={() => void check()}>
          {checking ? "Checking…" : "Check now"}
        </button>
      </div>
      {status?.error && <div className="mcp-feedback">{status.error}</div>}
      {feedback && <div className="mcp-feedback">{feedback}</div>}
    </div>
  );
}
