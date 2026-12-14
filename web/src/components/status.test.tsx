import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StatusBadge } from "./status";

describe("StatusBadge", () => {
  it("translates known statuses and keeps unknown ones", () => {
    render(
      <>
        <StatusBadge status="ONLINE" />
        <StatusBadge status="STALE" />
        <StatusBadge status="WEIRD" />
      </>,
    );
    expect(screen.getByText("En línea")).toHaveAttribute("data-status", "ONLINE");
    expect(screen.getByText("Obsoleto")).toBeInTheDocument();
    expect(screen.getByText("WEIRD")).toBeInTheDocument();
  });
});
