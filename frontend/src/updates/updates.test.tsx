import React from "react";
import { beforeEach, describe, expect, it } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../App";
import { resetBackend, setUpdate, updateCalls } from "../test/fakeBackend";

const NEW_VERSION = { latest: "1.2.0", available: true, show: true, notes: "- Faster boards\n- Fixes" };

beforeEach(() => {
  resetBackend({ tickets: { default: [{ id: 1, name: "Draft roadmap" }] } });
});

async function renderApp() {
  render(<App />);
  await screen.findByText("Draft roadmap");
}

describe("update banner", () => {
  it("stays out of the way when there is no update", async () => {
    await renderApp();
    expect(screen.queryByText(/is available/)).toBeNull();
  });

  it("shows the new version and installs it from the banner", async () => {
    setUpdate(NEW_VERSION);
    const user = userEvent.setup();
    await renderApp();
    expect(await screen.findByText("Tinier Todo 1.2.0 is available")).toBeTruthy();
    expect(screen.getByText("You have 1.1.0.")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Update now" }));
    expect(updateCalls).toContain("install");
    // The progress bar replaces the buttons while it works.
    expect(await screen.findByLabelText("Update progress")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Update now" })).toBeNull();
  });

  it("shows the release notes on request", async () => {
    setUpdate(NEW_VERSION);
    const user = userEvent.setup();
    await renderApp();
    await user.click(await screen.findByRole("button", { name: "What's new" }));
    expect(await screen.findByText("Faster boards")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Hide what's new" }));
    expect(screen.queryByText("Faster boards")).toBeNull();
  });

  it("offers a download when this copy can't replace itself", async () => {
    setUpdate({ ...NEW_VERSION, canInstall: false, reason: "Move Tinier Todo to your Applications folder first." });
    const user = userEvent.setup();
    await renderApp();
    expect(screen.queryByRole("button", { name: "Update now" })).toBeNull();
    expect(await screen.findByText("Move Tinier Todo to your Applications folder first.")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Download" }));
    expect(updateCalls).toContain("open");
  });

  it.each([
    ["Remind me tomorrow", "snooze:1"],
    ["Remind me in a week", "snooze:7"],
    ["Skip this version", "skip"],
    ["Stop checking for updates", "checks:false"],
  ])("'%s' puts the banner away", async (label, call) => {
    setUpdate(NEW_VERSION);
    const user = userEvent.setup();
    await renderApp();
    await user.click(await screen.findByRole("button", { name: /Later/ }));
    await user.click(screen.getByRole("menuitem", { name: label }));
    expect(updateCalls).toContain(call);
    await waitFor(() => expect(screen.queryByText("Tinier Todo 1.2.0 is available")).toBeNull());
  });
});

describe("update settings", () => {
  it("turns automatic checks off and checks on demand", async () => {
    const user = userEvent.setup();
    const { SettingsModal } = await import("../components/dialogs");
    render(<SettingsModal onClose={() => undefined} />);
    const section = await screen.findByTestId("updates-section");
    expect(section.textContent).toContain("asks GitHub");
    expect(section.textContent).toContain("sends no account, boards or personal details");

    await user.click(screen.getByRole("button", { name: "Check now" }));
    expect(updateCalls).toContain("check");

    const toggle = section.querySelector("input[type=checkbox]") as HTMLInputElement;
    await user.click(toggle);
    expect(updateCalls).toContain("checks:false");
    await waitFor(() => expect(toggle.checked).toBe(false));
  });

  it("explains itself in a development build", async () => {
    setUpdate({ devBuild: true, current: "dev" });
    const { SettingsModal } = await import("../components/dialogs");
    render(<SettingsModal onClose={() => undefined} />);
    expect(await screen.findByText(/development build/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Check now" }) as HTMLButtonElement).disabled).toBe(true);
  });
});
