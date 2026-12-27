import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import FixedIpSelect from "./FixedIpSelect";
import type { ApiPoolAvailable } from "../api/types";

const ok: ApiPoolAvailable = {
  pool: { name: "default", cidr: "10.8.0.0/24", server_address: "10.8.0.1" },
  available: ["10.8.0.2", "10.8.0.3", "10.8.0.7"],
  next: "10.8.0.2",
};

describe("FixedIpSelect", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("lists the dynamic default and every available IP", async () => {
    const load = vi.fn().mockResolvedValue(ok);
    render(<FixedIpSelect value="" onChange={() => undefined} loadAvailable={load} />);
    const select = (await screen.findByRole("combobox")) as HTMLSelectElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    const options = Array.from(select.querySelectorAll("option"));
    expect(options.map((option) => option.value)).toEqual(["", "10.8.0.2", "10.8.0.3", "10.8.0.7"]);
    expect(options[0].textContent).toContain("动态分配");
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("keeps a current IP outside the available list selectable", async () => {
    const load = vi.fn().mockResolvedValue(ok);
    render(
      <FixedIpSelect
        value="10.8.0.9"
        onChange={() => undefined}
        loadAvailable={load}
        currentIp="10.8.0.9"
        currentIpLabel="申请值"
      />,
    );
    const select = (await screen.findByRole("combobox")) as HTMLSelectElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    const marked = Array.from(select.querySelectorAll("option")).find(
      (option) => option.value === "10.8.0.9",
    );
    expect(marked?.textContent).toContain("申请值");
    expect(select.value).toBe("10.8.0.9");
  });

  it("shows an error and reloads on retry", async () => {
    const load = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(ok);
    render(<FixedIpSelect value="" onChange={() => undefined} loadAvailable={load} />);
    expect(await screen.findByText("地址池可选 IP 读取失败")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    const select = (await screen.findByRole("combobox")) as HTMLSelectElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    expect(load).toHaveBeenCalledTimes(2);
  });
});
