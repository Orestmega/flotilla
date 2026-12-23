import test from "node:test";
import assert from "node:assert/strict";
import { inLang } from "./i18n-setup.mjs";
import { auditSearchText, describeSchedule } from "../static/js/views/common.js";
import { fold } from "../static/js/i18n-events.js";

test("schedules are described in words", () => {
  const cases = [
    ["* * * * *", "щохвилини", "every minute"],
    ["*/1 * * * *", "щохвилини", "every minute"],
    ["*/5 * * * *", "кожні 5 хвилин", "every 5 minutes"],
    ["*/2 * * * *", "кожні 2 хвилини", "every 2 minutes"],
    ["0 * * * *", "щогодини", "every hour"],
    ["15 * * * *", "щогодини на 15-й хвилині", "every hour at minute 15"],
    ["0 */1 * * *", "щогодини", "every hour"],
    ["0 */6 * * *", "кожні 6 годин", "every 6 hours"],
    ["0 3 * * *", "щодня о 03:00", "every day at 03:00"],
    ["30 9 * * 1-5", "у будні о 09:30", "on weekdays at 09:30"],
    ["0 9 * * 1", "щопонеділка о 09:00", "every Monday at 09:00"],
    ["0 9 * * 5", "щоп'ятниці о 09:00", "every Friday at 09:00"],
    ["0 9 * * 1,3", "щопонеділка та щосереди о 09:00", "every Monday and Wednesday at 09:00"],
    ["0 9 * * 5,1,3", "щопонеділка, щосереди та щоп'ятниці о 09:00", "every Monday, Wednesday and Friday at 09:00"],
    ["0 10 * * 0,6", "щосуботи та щонеділі о 10:00", "every Saturday and Sunday at 10:00"],
    ["0 10 * * tue-thu", "щовівторка, щосереди та щочетверга о 10:00", "every Tuesday, Wednesday and Thursday at 10:00"],
    ["0 9 * * MON-FRI", "у будні о 09:00", "on weekdays at 09:00"],
    ["0 9 * * 0-6", "щодня о 09:00", "every day at 09:00"],
    ["30 20,8 * * *", "щодня о 08:30 та 20:30", "every day at 08:30 and 20:30"],
    ["0 8,20 * * 1-5", "у будні о 08:00 та 20:00", "on weekdays at 08:00 and 20:00"],
    ["0 0 1 * *", "1-го числа щомісяця о 00:00", "on day 1 of every month at 00:00"],
    ["@daily", "щодня опівночі", "every day at midnight"],
    ["@every 1m", "щохвилини", "every minute"],
    ["@every 1h30m", "раз на 1 год 30 хв", "every 1 h 30 min"],
  ];
  for (const [cron, uk, en] of cases) {
    inLang("uk", () => assert.equal(describeSchedule(cron), uk));
    inLang("en", () => assert.equal(describeSchedule(cron), en));
  }
});

test("a schedule that has no simple description is shown as it is", () => {
  const odd = [
    "0 9 1 * 1", "75 * * * *", "0 25 * * *", "0 9 * * 7", "0 9 * * 1,8", "0 9 * * fri-mon", "0 9 * * day", "0 9 * * 1-2-3", "0 9 * * 1,", "0 8,25 * * *",
    "0 9-17 * * *", "0 1,2,3,4,5 * * *", "0 0 0 * *", "0 0 1,15 * *", "0 0 1 6 *", "daily", "",
  ];
  for (const cron of odd) {
    assert.equal(describeSchedule(cron), cron);
  }
  assert.equal(describeSchedule(undefined), "");
});

test("the search finds people's actions by the shown words and by the server's", () => {
  const entry = { user: "anna", userKind: "User", action: "scale", resource: "deployments", name: "web", project: "shop", detail: "replicas: 2 → 3", allowed: true, code: 200 };
  inLang("uk", () => {
    const text = auditSearchText(entry);
    for (const query of ["Anna", "масштабування", "застосунок", "web", "shop", "екземпляри: 2 → 3", "replicas", "scale", "deployments"]) {
      assert.ok(text.includes(fold(query)), query);
    }
    assert.ok(!text.includes(fold("заборонено")));
    assert.ok(auditSearchText({ ...entry, allowed: false, code: 403 }).includes(fold("заборонено")));
    assert.ok(auditSearchText({ action: "login", resource: "session", allowed: true, code: 401 }).includes(fold("Невдалий вхід")));
    // a sign-in to an account that does not exist, see noteSignIn() in pkg/auth/http.go
    const stranger = { userKind: "", user: "unknown", action: "login", resource: "session", detail: "no account with this name", allowed: true, code: 401 };
    for (const query of ["невідомо", "unknown", "немає акаунта", "no account"]) assert.ok(auditSearchText(stranger).includes(fold(query)), query);
    // a person may really be called that
    assert.ok(!auditSearchText({ ...stranger, userKind: "User", detail: "" }).includes(fold("невідомо")));
  });
});
