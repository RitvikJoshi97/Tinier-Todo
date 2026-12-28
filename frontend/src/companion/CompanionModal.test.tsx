import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CompanionModal } from "./CompanionModal";

const api = vi.hoisted(() => ({
  GetCompanionStatus: vi.fn(),
  SetCompanionEnabled: vi.fn(),
  StartCompanionPairing: vi.fn(),
  CancelCompanionPairing: vi.fn(),
  AnswerCompanionPairing: vi.fn(),
  RevokeCompanionDevice: vi.fn(),
}));
vi.mock("../../wailsjs/go/main/App", () => api);
vi.mock("../../wailsjs/runtime/runtime", () => ({ EventsOn: () => () => {} }));

const status = { enabled: true, running: true, port: 3536, devices: [], pending: null, vpn: false };

describe("CompanionModal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("shows a QR code and cancels it when closed", async () => {
    api.GetCompanionStatus.mockResolvedValue(status);
    api.StartCompanionPairing.mockResolvedValue({
      image: "data:image/png;base64,",
      link: "tinytodo://pair?d=x",
      expiresAt: new Date(Date.now() + 60_000).toISOString(),
    });
    const view = render(<CompanionModal onClose={() => {}} />);
    await userEvent.click(await screen.findByRole("button", { name: "Pair a device" }));
    expect(await screen.findByAltText("Pairing QR code")).toBeTruthy();
    view.unmount();
    expect(api.CancelCompanionPairing).toHaveBeenCalled();
  });

  it("says why devices can't connect and offers another port", async () => {
    api.GetCompanionStatus.mockResolvedValue({ ...status, running: false, error: "port 3536 is not available" });
    api.SetCompanionEnabled.mockResolvedValue({ ...status, port: 4000 });
    render(<CompanionModal onClose={() => {}} />);
    expect(await screen.findByText(/port 3536 is not available/)).toBeTruthy();
    await userEvent.clear(screen.getByLabelText("Port"));
    await userEvent.type(screen.getByLabelText("Port"), "4000");
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(api.SetCompanionEnabled).toHaveBeenCalledWith(true, 4000);
  });

  it("asks before letting a device in", async () => {
    api.GetCompanionStatus.mockResolvedValue({ ...status, pending: { id: "r1", deviceName: "My iPhone" } });
    render(<CompanionModal onClose={() => {}} />);
    await userEvent.click(await screen.findByRole("button", { name: "Allow" }));
    expect(api.AnswerCompanionPairing).toHaveBeenCalledWith("r1", true);
  });

  it("says it works away from home only once a device has proved it", async () => {
    api.GetCompanionStatus.mockResolvedValue({ ...status, vpn: true });
    const view = render(<CompanionModal onClose={() => {}} />);
    expect(await screen.findByText(/Now finish on your phone/)).toBeTruthy();
    view.unmount();

    const device = { id: "d", name: "My iPhone", createdAt: "", lastSeen: "", lastAway: "2026-12-28T00:00:00Z" };
    api.GetCompanionStatus.mockResolvedValue({ ...status, vpn: true, devices: [device] });
    render(<CompanionModal onClose={() => {}} />);
    expect(await screen.findByText(/can reach this computer from anywhere/)).toBeTruthy();
  });
});
