import { render } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { Button } from "./Button";
import { Details } from "./Details";
import { Time } from "./Time";

test("shows 0, and a dash only for nothing", () => {
  const items = [0, "", null, "text"].map((value, i) => ({ label: `${i}`, value }));
  const { container } = render(<Details items={items} />);
  expect([...container.querySelectorAll("dd")].map((value) => value.textContent)).toEqual(["0", "–", "–", "text"]);
});

test("shows what is no date as it is", () => {
  const shown = [null, "", "soon", "2026-13-45"].map((value) => render(<Time value={value} />).container.textContent);
  expect(shown).toEqual(["–", "–", "soon", "2026-13-45"]);
});

test("a link that is off does nothing", async () => {
  const onClick = vi.fn();
  const { getByText } = render(
    <Button href="/orders" disabled onClick={onClick}>
      Orders
    </Button>,
  );
  await userEvent.click(getByText("Orders"));
  expect(onClick).not.toHaveBeenCalled();
});
