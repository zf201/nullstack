import { render, screen } from "@testing-library/preact";
import { expect, test } from "vitest";
import { Table } from "./Table";

const rows = [
  { id: "1", name: "Offer", day: "24 Dec", total: 0 },
  { id: "2", name: "Invoice", day: null, total: 5 },
  { id: "3", name: "Letter", day: null, total: null },
];

test("the line for phones has every part but the empty ones", () => {
  render(<Table label="Papers" rows={rows} columns={[{ header: "Name", cell: ({ name }) => name }]} secondary={({ day, total }) => [day, total, "", false]} />);
  const parts = screen.getAllByRole("cell").map((cell) => [...cell.querySelectorAll("span span")].map((part) => part.textContent));
  expect(parts).toEqual([["24 Dec", "0"], ["5"], []]);
});
