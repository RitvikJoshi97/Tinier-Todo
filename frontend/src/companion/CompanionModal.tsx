import { useEffect, useState } from "react";
import {
  AnswerCompanionPairing,
  CancelCompanionPairing,
  GetCompanionStatus,
  RevokeCompanionDevice,
  SetCompanionEnabled,
  StartCompanionPairing,
} from "../../wailsjs/go/main/App";
import { main } from "../../wailsjs/go/models";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { Modal } from "../components/Modal";

const message = (error: unknown) => (error instanceof Error ? error.message : String(error));
const date = (value: string) => (value ? new Date(value).toLocaleDateString() : "never");

/** Connecting the iPhone and iPad app: on/off, the pairing QR code and the paired devices. */
export function CompanionModal({ onClose }: { onClose: () => void }) {
  const [status, setStatus] = useState<main.CompanionStatus | null>(null);
  const [pairing, setPairing] = useState<main.CompanionPairing | null>(null);
  const [feedback, setFeedback] = useState("");
  const [settingUp, setSettingUp] = useState(false);
  const [port, setPort] = useState<string | null>(null); // null until edited

  const refresh = () =>
    GetCompanionStatus()
      .then((next) => {
        setStatus(next);
        if (next.pending) setPairing(null); // the code has been used
      })
      .catch((error) => setFeedback(message(error)));

  useEffect(() => {
    void refresh();
    const off = EventsOn("companionChanged", () => void refresh());
    return () => {
      off();
      // A code must not stay usable once nobody is looking at it.
      void CancelCompanionPairing();
    };
  }, []);

  // While the steps are open, notice each one as it's done.
  useEffect(() => {
    if (!settingUp) return;
    const timer = setInterval(() => void refresh(), 3000);
    return () => clearInterval(timer);
  }, [settingUp]);

  // Take the code down when it expires.
  useEffect(() => {
    if (!pairing) return;
    const timer = setTimeout(() => setPairing(null), Date.parse(pairing.expiresAt) - Date.now());
    return () => clearTimeout(timer);
  }, [pairing]);

  const run = async (action: () => Promise<void>) => {
    setFeedback("");
    try {
      await action();
    } catch (error) {
      setFeedback(message(error));
    }
  };

  const toggle = (enabled: boolean) =>
    run(async () => {
      setPairing(null);
      setStatus(await SetCompanionEnabled(enabled, status?.port ?? 3536));
    });

  return (
    <Modal title="iPhone & iPad" contentClassName="mcp-modal" onClose={onClose}>
      <div className="mcp-settings-grid">
        <div className="mcp-toggle-row">
          <div>
            <div className="mcp-setting-label">Allow paired devices to connect</div>
            <div className="mcp-setting-hint">
              Over your own network or VPN, encrypted, while Tinier Todo is open. Your system may ask
              you to allow incoming connections.
            </div>
          </div>
          <label className="mcp-toggle">
            <input
              type="checkbox"
              checked={status?.enabled ?? false}
              disabled={!status}
              onChange={(e) => void toggle(e.target.checked)}
            />
            <span>{status?.enabled ? "On" : "Off"}</span>
          </label>
        </div>

        {status?.enabled && !status.running && (
          <form
            className="companion-failed"
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => setStatus(await SetCompanionEnabled(true, Number(port || status.port))));
            }}
          >
            <div className="mcp-setting-label" role="alert">
              Devices can't connect
            </div>
            <div className="mcp-setting-hint">
              {status.error || "The connection isn't running."} Close whatever is using the port and try
              again, or choose another one. After changing the port, pair your devices again.
            </div>
            <div className="mcp-token-row">
              <input
                type="number"
                min={1024}
                max={65535}
                aria-label="Port"
                value={port ?? String(status.port)}
                onChange={(e) => setPort(e.target.value)}
              />
              <button type="submit" className="mcp-save-btn">
                Try again
              </button>
            </div>
          </form>
        )}

        {status?.pending && (
          <div className="companion-request" role="alert">
            <div className="mcp-setting-label">Allow “{status.pending.deviceName}”?</div>
            <div className="mcp-setting-hint">It will be able to read and change all your boards.</div>
            <div className="mcp-token-row">
              <button
                type="button"
                className="mcp-save-btn"
                onClick={() => void AnswerCompanionPairing(status.pending!.id, true)}
              >
                Allow
              </button>
              <button
                type="button"
                className="secondary-btn"
                onClick={() => void AnswerCompanionPairing(status.pending!.id, false)}
              >
                Don't allow
              </button>
            </div>
          </div>
        )}

        {status?.running && !status.pending && (
          <div>
            {pairing ? (
              <div className="companion-pairing">
                <img src={pairing.image} alt="Pairing QR code" width={240} height={240} />
                <div className="mcp-setting-hint">
                  Scan this in Tinier Todo on your iPhone or iPad. It works once and expires in 2
                  minutes.
                </div>
                <button
                  type="button"
                  className="link-button"
                  onClick={() =>
                    void run(async () => {
                      await navigator.clipboard.writeText(pairing.link);
                      setFeedback("Pairing link copied.");
                    })
                  }
                >
                  Can't scan? Copy the pairing link
                </button>
              </div>
            ) : (
              <button
                type="button"
                className="mcp-save-btn"
                onClick={() => void run(async () => setPairing(await StartCompanionPairing()))}
              >
                Pair a device
              </button>
            )}
          </div>
        )}

        {status && status.devices.length > 0 && (
          <div>
            <div className="mcp-setting-label">Paired devices</div>
            <ul className="companion-devices">
              {status.devices.map((device) => (
                <li key={device.id}>
                  <span>
                    {device.name}
                    <span className="mcp-setting-hint">
                      {" "}
                      · last connected {date(device.lastSeen)} ·{" "}
                      {Date.parse(device.expiresAt) < Date.now()
                        ? "expired, pair again"
                        : `expires ${date(device.expiresAt)}`}
                    </span>
                  </span>
                  <button
                    type="button"
                    className="link-button link-button-danger"
                    aria-label={`Remove ${device.name}`}
                    onClick={() => void run(async () => setStatus(await RevokeCompanionDevice(device.id)))}
                  >
                    Remove
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}

        {status?.running && (
          <AwayFromHome status={status} settingUp={settingUp} onSetUp={() => setSettingUp((v) => !v)} />
        )}

        {feedback && <div className="mcp-feedback">{feedback}</div>}
      </div>
    </Modal>
  );
}

/** Whether a paired device can reach this computer from elsewhere, and how to get there. */
function AwayFromHome({
  status,
  settingUp,
  onSetUp,
}: {
  status: main.CompanionStatus;
  settingUp: boolean;
  onSetUp: () => void;
}) {
  // Only a device that has actually connected through the VPN proves it works.
  const proven = status.devices.find((device) => device.lastAway);
  const working = status.vpn && proven;

  return (
    <div>
      <div className="mcp-setting-label">Away from home</div>
      <div className="mcp-token-row">
        <span className="mcp-setting-hint">
          {working
            ? `● Working. “${proven.name}” can reach this computer from anywhere.`
            : status.vpn
              ? "◐ This computer is ready. Now finish on your phone."
              : "○ Off. Your devices connect on this network only."}
        </span>
        {!working && (
          <button type="button" className="secondary-btn" aria-expanded={settingUp} onClick={onSetUp}>
            {settingUp ? "Hide steps" : "Set up…"}
          </button>
        )}
      </div>
      {!working && settingUp && (
        <ol className="companion-steps">
          <li>
            Install Tailscale on this computer and sign in: <code>tailscale.com/download</code>
            {status.vpn && " ✓ Found"}
          </li>
          <li>Install Tailscale on your iPhone or iPad and sign in with the same account.</li>
          <li>Open Tinier Todo there, go to Settings → Use away from home, and check the connection.</li>
        </ol>
      )}
    </div>
  );
}
