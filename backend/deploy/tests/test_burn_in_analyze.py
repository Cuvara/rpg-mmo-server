"""Synthetic offline fixtures; run with Python's unittest discovery."""

import contextlib
import copy
import argparse
from datetime import datetime, timedelta, timezone
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "host" / "burn-in-analyze.py"
SPEC = importlib.util.spec_from_file_location("burn_in_analyze", SCRIPT)
analyzer = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(analyzer)


class BurnInAnalyzeTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.start = datetime(2026, 1, 1, tzinfo=timezone.utc)
        self.end = self.start + timedelta(days=7)
        self.rows = []
        for hour in range(169):
            self.rows.append({
                "schema": "rpg-burn-in/1", "ts": self.at(hour), "burn_in_id": "test-week",
                "host": {"boot_id": "boot-a", "uptime_s": 3600 * (hour + 1),
                         "disk_root_pct": 40, "disk_docker_pct": 20, "mem_avail_pct": 60},
                "containers": [{"name": "nakama", "id": "container-a", "project": "rpg-mmo-meta",
                                "state": "running", "health": "healthy", "restart_count": 0,
                                "started_at": self.at(-1), "finished_at": "", "exit_code": 0,
                                "oom_killed": False}],
                "timers": [{"unit": "rpg-offsite-backup.service", "load_state": "loaded",
                            "active_state": "inactive", "result": "success", "exec_main_status": 0,
                            "last_exit_ts": self.at((hour // 24) * 24)}],
                "probes": {"nakama_health": True, "prometheus": {"targets_up": 3, "targets_down": 0,
                           "alerts_firing": 0, "alerts_firing_names": []}},
                "deploy_hold": {}, "collector": {"version": "1", "errors": []}})
        self.smokes = [{"databaseId": day + 1, "event": "schedule", "conclusion": "success",
                        "createdAt": self.at(day * 24 + 1),
                        "jobs": [{"steps": [{"name": "Check configuration", "conclusion": "success"},
                                              {"name": "Run smoketest", "conclusion": "success"}]}]}
                       for day in range(7)]
        self.deploys = []
        self.spot = {"result": "PASS", "started_at": self.at(72), "finished_at": self.at(73),
                     "set_id": "set-a", "checks": ["restore"]}
        self.planned = None
        self.extra_log = ""

    def at(self, hour):
        return analyzer.iso(self.start + timedelta(hours=hour))

    def arguments(self):
        for name, value in (("smoke.json", self.smokes), ("deploy.json", self.deploys), ("spot.json", self.spot)):
            (self.root / name).write_text(json.dumps(value), encoding="utf-8")
        (self.root / "log.jsonl").write_text(
            "\n".join(json.dumps(row) for row in self.rows) + "\n" + self.extra_log, encoding="utf-8")
        args = ["--log", str(self.root / "log.jsonl"), "--start", self.at(0), "--end", self.at(168),
                "--smoke-runs", str(self.root / "smoke.json"), "--deploy-runs", str(self.root / "deploy.json")]
        if self.spot is not None:
            args += ["--spotcheck", str(self.root / "spot.json")]
        if self.planned:
            (self.root / "planned.tsv").write_text(self.planned, encoding="utf-8")
            args += ["--planned", str(self.root / "planned.tsv")]
        return args

    def run_report(self, extra=None):
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = analyzer.main(self.arguments() + ["--json"] + (extra or []))
        self.assertEqual(stderr.getvalue(), "")
        return code, json.loads(stdout.getvalue())

    def verdict(self, rule, expected, code=None):
        status, report = self.run_report()
        self.assertEqual(next(r["verdict"] for r in report["rules"] if r["rule"] == rule), expected)
        if code is not None:
            self.assertEqual(status, code)
        return report

    def change_after(self, hour, key, value):
        for row in self.rows[hour:]:
            row["containers"][0][key] = value

    def test_all_pass_week(self):
        code, report = self.run_report()
        self.assertEqual(code, 0)
        self.assertEqual(report["overall"], "PASS")
        self.assertEqual(len(report["rules"]), 5)

    def test_unplanned_restart(self):
        self.change_after(10, "restart_count", 1)
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["kind"], "restart_policy")

    def test_restart_in_failed_deploy_is_planned(self):
        self.change_after(10, "restart_count", 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(9.5), "updatedAt": self.at(9.8),
                         "conclusion": "failure"}]
        self.verdict("R2", "PASS", 0)

    def test_deploy_grace(self):
        self.change_after(10, "restart_count", 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(8), "updatedAt": self.at(8.8)}]
        self.verdict("R2", "PASS", 0)
        code, _ = self.run_report(["--deploy-grace-min", "0"])
        self.assertEqual(code, 1)

    def test_old_deploy_run_with_late_updated_at_does_not_plan_events(self):
        self.change_after(10, "restart_count", 1)
        # Created before the window, touched by log expiry during it: about 100 days long.
        self.deploys = [{"databaseId": 77, "createdAt": self.at(-2400), "updatedAt": self.at(150)}]
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["classification"], "UNPLANNED")
        self.assertEqual(report["information"]["deploy_runs"], [])
        self.assertEqual(report["information"]["rejected_deploy_runs"], [
            {"id": "77", "start": self.at(-2400), "end": self.at(150), "reason": "exceeds_max_run"}])

    def test_deploy_run_of_exactly_the_maximum_is_accepted(self):
        self.change_after(10, "restart_count", 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(5), "updatedAt": self.at(11)}]
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["information"]["rejected_deploy_runs"], [])
        self.assertEqual(len(report["information"]["deploy_runs"]), 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(5), "updatedAt": self.at(11.001)}]
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(len(report["information"]["rejected_deploy_runs"]), 1)

    def test_normal_deploy_run_still_covers_its_event(self):
        self.change_after(10, "restart_count", 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(9.2), "updatedAt": self.at(9.7)}]
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["events"][0]["classification"], "PLANNED")
        self.assertEqual(report["information"]["rejected_deploy_runs"], [])

    def test_long_deploy_run_outside_the_window_is_not_reported(self):
        self.deploys = [{"databaseId": 78, "createdAt": self.at(-2400), "updatedAt": self.at(-48)}]
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["information"]["rejected_deploy_runs"], [])

    def test_max_deploy_run_hours_option_widens_the_limit(self):
        self.change_after(10, "restart_count", 1)
        self.deploys = [{"databaseId": 44, "createdAt": self.at(2), "updatedAt": self.at(10)}]
        self.verdict("R2", "FAIL", 1)
        code, _ = self.run_report(["--max-deploy-run-hours", "8"])
        self.assertEqual(code, 0)

    def test_invalid_max_deploy_run_hours_exit_two(self):
        for value in ("0", "-1", "nan", "inf"):
            with self.subTest(value=value), contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(analyzer.main(self.arguments() + ["--max-deploy-run-hours", value]), 2)

    def test_recreate(self):
        self.change_after(10, "id", "container-b")
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["kind"], "recreate")

    def test_manual_stop_start(self):
        self.change_after(10, "started_at", self.at(9.5))
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["kind"], "manual_start")

    def test_manual_restart_resets_restart_count(self):
        self.change_after(0, "restart_count", 3)
        self.change_after(10, "restart_count", 0)
        self.change_after(10, "started_at", self.at(9.5))
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["manual_start"])
        self.assertEqual(report["events"][0]["classification"], "UNPLANNED")
        self.assertEqual(report["events"][0]["from"], self.at(9))
        self.assertEqual(report["events"][0]["to"], self.at(10))

    def test_reboot_unplanned(self):
        for row in self.rows[10:]:
            row["host"]["boot_id"] = "boot-b"
        self.verdict("R2", "FAIL", 1)

    def test_reboot_planned(self):
        for row in self.rows[10:]:
            row["host"]["boot_id"] = "boot-b"
        self.planned = f"start_iso\tend_iso\tkind\tnote\n{self.at(9)}\t{self.at(10)}\tmaintenance\treboot\n"
        self.verdict("R2", "PASS", 0)

    def test_planned_window_exactly_two_hours_is_allowed(self):
        self.change_after(10, "restart_count", 1)
        self.planned = f"{self.at(9)}\t{self.at(11)}\tmaintenance\tdeploy\n"
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["information"]["rejected_planned_windows"], [])

    def test_planned_window_over_two_hours_is_reported_and_not_used(self):
        self.change_after(10, "restart_count", 1)
        self.planned = f"{self.at(9)}\t{self.at(11.001)}\tmaintenance\tprivate note\n"
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["classification"], "UNPLANNED")
        self.assertEqual(report["information"]["rejected_planned_windows"], [
            {"start": self.at(9), "end": self.at(11.001), "reason": "exceeds_2h"}])
        self.assertNotIn("private note", json.dumps(report))

    def test_deploy_cannot_plan_host_reboot(self):
        for row in self.rows[10:]:
            row["host"]["boot_id"] = "boot-b"
        self.deploys = [{"databaseId": 44, "createdAt": self.at(9), "updatedAt": self.at(10)}]
        self.verdict("R2", "FAIL", 1)

    def test_oom_even_in_planned_window(self):
        self.rows[10]["containers"][0]["oom_killed"] = True
        self.planned = f"{self.at(9)}\t{self.at(10)}\tmaintenance\tdeploy\n"
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual(report["events"][0]["kind"], "oom")

    def test_disappear_reappear(self):
        self.rows[10]["containers"] = []
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["disappeared", "reappeared"])

    def test_disappeared_events_in_one_interval_are_sorted_by_name(self):
        # Set order follows string hash randomisation; the output must not.
        names = ["zeta", "alpha", "mu", "beta", "omega", "kappa", "delta", "sigma"]
        template = self.rows[0]["containers"][0]
        for hour, row in enumerate(self.rows):
            if hour < 10:
                row["containers"] += [dict(template, name=name, id=f"id-{name}", project="other")
                                      for name in names]
        _, report = self.run_report()
        gone = [e["name"] for e in report["events"] if e["kind"] == "disappeared"]
        self.assertEqual(gone, sorted(names))

    def test_docker_error_rows_preserve_container_state(self):
        original = copy.deepcopy(self.rows)
        for code in ("docker_ps", "docker_inspect"):
            for partial in (False, True):
                with self.subTest(code=code, partial=partial):
                    self.rows = copy.deepcopy(original)
                    self.rows[10]["collector"]["errors"] = [code]
                    self.rows[10]["containers"] = [] if not partial else [
                        dict(self.rows[10]["containers"][0], id="partial", oom_killed=True)]
                    report = self.verdict("R2", "PASS", 0)
                    self.assertEqual(report["events"], [])
                    self.assertEqual(report["information"]["missing_container_rows"], 1)
                    self.assertEqual(report["information"]["collector_error_count"], 1)

    def test_restart_after_docker_error_uses_last_valid_interval(self):
        self.rows[10]["containers"] = []
        self.rows[10]["collector"]["errors"] = ["docker_inspect"]
        self.change_after(11, "restart_count", 1)
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["restart_policy"])
        self.assertEqual(report["events"][0]["from"], self.at(9))
        self.assertEqual(report["events"][0]["to"], self.at(11))
        self.planned = f"{self.at(9.5)}\t{self.at(10)}\tmaintenance\tdeploy\n"
        self.verdict("R2", "PASS", 0)

    def test_host_reboot_on_docker_error_row_is_still_detected(self):
        self.rows[10]["containers"] = []
        self.rows[10]["collector"]["errors"] = ["docker_ps"]
        for row in self.rows[10:]:
            row["host"]["boot_id"] = "boot-b"
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["host_reboot"])

    def test_no_valid_container_snapshot_is_incomplete(self):
        for row in self.rows:
            row["containers"] = []
            row["collector"]["errors"] = ["docker_ps"]
        report = self.verdict("R2", "INCOMPLETE", 3)
        self.assertEqual(report["events"], [])
        self.assertEqual(report["information"]["missing_container_rows"], 169)

    def test_preexisting_oom_is_information_after_initial_docker_error(self):
        self.change_after(0, "oom_killed", True)
        self.change_after(0, "finished_at", self.at(-0.5))
        self.rows[0]["containers"] = []
        self.rows[0]["collector"]["errors"] = ["docker_inspect"]
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["events"], [])
        self.assertEqual(report["information"]["preexisting_oom_names"], ["nakama"])

    def test_persistent_oom_flag_counts_one_event(self):
        self.change_after(10, "oom_killed", True)
        self.change_after(10, "finished_at", self.at(9.5))
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["oom"])

    def test_changed_finish_time_counts_another_oom(self):
        self.change_after(0, "oom_killed", True)
        self.change_after(0, "finished_at", self.at(-0.5))
        self.change_after(10, "finished_at", self.at(9.5))
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["oom"])
        self.assertEqual(report["events"][0]["to"], self.at(10))

    def test_oom_after_docker_error_uses_last_valid_state(self):
        self.rows[10]["containers"] = []
        self.rows[10]["collector"]["errors"] = ["docker_inspect"]
        self.change_after(11, "oom_killed", True)
        report = self.verdict("R2", "FAIL", 1)
        self.assertEqual([e["kind"] for e in report["events"]], ["oom"])
        self.assertEqual(report["events"][0]["from"], self.at(9))

    def test_out_of_scope_restart_is_information(self):
        for index, row in enumerate(self.rows):
            other = copy.deepcopy(row["containers"][0])
            other.update(name="other", project="other-project", restart_count=int(index >= 10))
            row["containers"].append(other)
        report = self.verdict("R2", "PASS", 0)
        self.assertEqual(report["events"][0]["scope"], "out")

    def test_coverage_gap(self):
        del self.rows[10:30]
        report = self.verdict("R3", "INCOMPLETE", 3)
        self.assertEqual(report["rules"][2]["evidence"]["gaps_over_2h"][0]["hours"], 21)

    def test_duplicate_snapshots_do_not_inflate_coverage(self):
        self.rows = self.rows[:10] * 20
        self.verdict("R3", "INCOMPLETE")

    def test_install_sample_and_timer_phase_leave_seven_missed_slots(self):
        # Install at :00, then timer samples at :07, 1:07, ... 167:07.
        original = copy.deepcopy(self.rows)
        self.rows = [original[0]] + [dict(row, ts=self.at(hour + 7 / 60))
                                          for hour, row in enumerate(original[:168])]
        report = self.verdict("R3", "PASS", 0)
        self.assertEqual(report["rules"][2]["evidence"]["hourly_slots"], 168)
        del self.rows[20:27]
        report = self.verdict("R3", "PASS", 0)
        self.assertEqual(report["rules"][2]["evidence"]["hourly_slots"], 161)
        del self.rows[20]
        self.verdict("R3", "INCOMPLETE", 3)

    def test_six_smokes_completed_window(self):
        self.smokes.pop()
        self.verdict("R1", "FAIL", 1)

    def test_six_smokes_open_window(self):
        self.smokes.pop()
        import argparse
        arguments = self.arguments()
        args = argparse.Namespace(log=arguments[1], start=self.at(0), end=self.at(168),
                                  smoke_runs=str(self.root / "smoke.json"), deploy_runs=str(self.root / "deploy.json"),
                                  spotcheck=str(self.root / "spot.json"), projects="rpg-mmo-meta", planned=None,
                                  deploy_grace_min=20)
        report = analyzer.analyze(args, now=self.start + timedelta(days=6))
        self.assertEqual(report["rules"][0]["verdict"], "INCOMPLETE")

    def test_skipped_smoke_step_fails_successful_workflow(self):
        self.smokes[0]["jobs"][0]["steps"][1]["conclusion"] = "skipped"
        self.verdict("R1", "FAIL", 1)

    def test_missing_smoke_step(self):
        self.smokes[0]["jobs"][0]["steps"].pop()
        self.verdict("R1", "FAIL", 1)

    def test_failed_smoke_workflow(self):
        self.smokes[0]["conclusion"] = "failure"
        self.verdict("R1", "FAIL", 1)

    def test_in_progress_smoke_is_incomplete_after_end(self):
        for conclusion in ("", None):
            with self.subTest(conclusion=conclusion):
                self.smokes[-1].update(conclusion=conclusion, jobs=[])
                report = self.verdict("R1", "INCOMPLETE", 3)
                self.assertEqual(report["rules"][0]["evidence"]["in_progress_run_ids"], ["7"])
                self.assertEqual(report["rules"][0]["evidence"]["failed_or_unexecuted_run_ids"], [])
        self.smokes[-1].update(conclusion="success", jobs=[
            {"steps": [{"name": "Run smoketest", "conclusion": "success"}]}])
        self.verdict("R1", "PASS", 0)

    def test_in_progress_extra_smoke_prevents_pass_with_seven_successes(self):
        self.smokes.append(dict(self.smokes[-1], databaseId=8, conclusion="", jobs=[]))
        self.verdict("R1", "INCOMPLETE", 3)

    def test_failed_smoke_still_fails_with_another_in_progress(self):
        self.smokes[0]["conclusion"] = "failure"
        self.smokes[-1]["conclusion"] = ""
        self.verdict("R1", "FAIL", 1)

    def test_manual_runs_do_not_count(self):
        self.smokes[-1]["event"] = "workflow_dispatch"
        self.verdict("R1", "FAIL", 1)

    def test_duplicate_runs_do_not_count_twice(self):
        self.smokes = [self.smokes[0]] * 7
        self.verdict("R1", "FAIL", 1)

    def test_nullable_collector_fields(self):
        for row in self.rows:
            other = copy.deepcopy(row["containers"][0])
            other.update(name="non-compose", project=None, started_at=None)
            row["containers"].append(other)
            row["probes"]["prometheus"]["alerts_firing_names"] = None
        self.verdict("R3", "PASS", 0)

    def test_missing_spotcheck(self):
        self.spot = None
        self.verdict("R5", "INCOMPLETE", 3)

    def test_spotcheck_day_two(self):
        self.spot.update(started_at=self.at(24), finished_at=self.at(25))
        self.verdict("R5", "FAIL", 1)

    def test_spotcheck_failed(self):
        self.spot["result"] = "FAIL"
        self.verdict("R5", "FAIL", 1)

    def test_backup_interval_thirty_hours(self):
        for hour, row in enumerate(self.rows):
            row["timers"][0]["last_exit_ts"] = self.at((hour // 30) * 30)
        report = self.verdict("R4", "FAIL", 1)
        self.assertEqual(report["rules"][3]["evidence"]["max_interval_hours"], 30)

    def test_backup_failure_is_listed(self):
        self.rows[10]["timers"][0].update(result="exit-code", last_exit_ts=self.at(10))
        report = self.verdict("R4", "PASS", 0)
        self.assertEqual(report["rules"][3]["evidence"]["failure_times"], [self.at(10)])

    def test_malformed_lines_counted_not_fatal(self):
        self.extra_log = 'not json\n{"schema":"wrong"}\nnull\n'
        report = self.verdict("R3", "PASS", 0)
        self.assertEqual(report["rules"][2]["evidence"]["malformed_lines"], 3)

    def test_invalid_container_entries_preserve_snapshot_and_valid_containers(self):
        original = copy.deepcopy(self.rows)
        invalid_entries = [None, "invalid", {"name": None},
                           dict(original[10]["containers"][0], name=None),
                           dict(original[10]["containers"][0], id=None),
                           dict(original[10]["containers"][0], restart_count=True),
                           dict(original[10]["containers"][0], project=[])]
        for invalid in invalid_entries:
            with self.subTest(invalid=invalid):
                self.rows = copy.deepcopy(original)
                self.change_after(10, "restart_count", 1)
                self.rows[10]["containers"].append(invalid)
                self.rows[10]["host"]["disk_root_pct"] = 92
                self.rows[10]["probes"]["nakama_health"] = False
                report = self.verdict("R2", "FAIL", 1)
                self.assertEqual([e["kind"] for e in report["events"]], ["restart_policy"])
                self.assertEqual(report["events"][0]["to"], self.at(10))
                self.assertEqual(report["rules"][2]["evidence"]["found"], 169)
                self.assertEqual(report["rules"][2]["evidence"]["malformed_lines"], 0)
                self.assertEqual(report["information"]["invalid_container_entries"], 1)
                self.assertEqual(report["information"]["max_disk_root_pct"], 92)
                self.assertEqual(report["information"]["nakama_health_fail_count"], 1)

    def test_information_and_secret_redaction(self):
        self.rows[10]["collector"]["errors"] = ["secret https://example.invalid/?token=secret"]
        self.rows[10]["probes"]["nakama_health"] = False
        for row in self.rows[10:12]:
            row["probes"]["prometheus"]["alerts_firing_names"] = ["HighMemory"]
        _, report = self.run_report()
        info = report["information"]
        self.assertEqual(info["collector_error_count"], 1)
        self.assertEqual(info["nakama_health_fail_count"], 1)
        self.assertEqual(info["firing_alerts"]["HighMemory"], {"first": self.at(10), "last": self.at(11)})
        self.assertNotIn("secret", json.dumps(report))

    def test_markdown_table_and_events(self):
        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            self.assertEqual(analyzer.main(self.arguments()), 0)
        self.assertIn("| Rule | Verdict | Evidence |", stdout.getvalue())
        self.assertIn("Events:", stdout.getvalue())

    def test_input_error_exit_two(self):
        args = self.arguments()
        (self.root / "smoke.json").write_text("broken", encoding="utf-8")
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(analyzer.main(args), 2)

    def test_invalid_window_exit_two(self):
        args = self.arguments() + ["--end", self.at(0)]
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(analyzer.main(args), 2)

    def analyze_at(self, hour, cut=None):
        self.arguments()
        args = argparse.Namespace(
            log=str(self.root / "log.jsonl"), start=self.at(0), end=self.at(168),
            smoke_runs=str(self.root / "smoke.json"), deploy_runs=str(self.root / "deploy.json"),
            spotcheck=str(self.root / "spot.json") if self.spot is not None else None,
            projects="rpg-mmo-meta", planned=str(self.root / "planned.tsv") if self.planned else None,
            deploy_grace_min=20, cut=self.at(cut) if cut is not None else None)
        return analyzer.analyze(args, now=self.start + timedelta(hours=hour))

    def test_open_backup_window_with_recent_completions_is_incomplete(self):
        self.rows = self.rows[:98]
        report = self.analyze_at(97.01)
        backup = report["rules"][3]
        self.assertEqual(backup["verdict"], "INCOMPLETE")
        self.assertTrue(backup["evidence"]["window_open"])
        self.assertEqual(backup["evidence"]["observed_until"], self.at(97))
        self.assertEqual(backup["evidence"]["max_interval_hours"], 24)
        self.assertEqual(report["rules"][2]["evidence"]["gaps_over_2h"], [])
        self.assertEqual(report["rules"][2]["evidence"]["expected"], 169)

    def test_open_backup_window_with_observed_gap_fails(self):
        self.rows = self.rows[:98]
        for row in self.rows[71:]:
            row["timers"][0]["last_exit_ts"] = self.at(70)
        report = self.analyze_at(97.01)
        self.assertEqual(report["rules"][3]["verdict"], "FAIL")
        self.assertEqual(report["rules"][3]["evidence"]["max_interval_hours"], 27)

    def test_open_window_without_snapshots_has_start_horizon(self):
        self.rows = []
        report = self.analyze_at(97)
        self.assertEqual(report["rules"][3]["verdict"], "INCOMPLETE")
        self.assertEqual(report["rules"][3]["evidence"]["observed_until"], self.at(0))
        self.assertEqual(report["rules"][3]["evidence"]["max_interval_hours"], 0)
        self.assertEqual(report["rules"][2]["evidence"]["gaps_over_2h"], [])

    def test_closed_window_keeps_end_gap_boundary(self):
        self.rows = self.rows[:98]
        report = self.analyze_at(168)
        self.assertEqual(report["rules"][3]["verdict"], "FAIL")
        self.assertEqual(report["rules"][3]["evidence"]["max_interval_hours"], 72)
        self.assertNotIn("window_open", report["rules"][3]["evidence"])
        self.assertEqual(report["rules"][2]["evidence"]["gaps_over_2h"], [
            {"from": self.at(97), "to": self.at(168), "hours": 71}])

    def test_cut_smoke_required_scales_with_whole_days(self):
        report = self.analyze_at(97, cut=97)
        smoke = report["rules"][0]
        self.assertEqual(smoke["verdict"], "PASS")
        self.assertEqual(smoke["evidence"]["scheduled_runs"], 5)
        self.assertEqual(smoke["evidence"]["required"], 4)
        self.assertEqual(smoke["evidence"]["window_end"], self.at(97))
        self.smokes = self.smokes[:3]
        report = self.analyze_at(97, cut=97)
        self.assertEqual(report["rules"][0]["verdict"], "FAIL")
        self.assertEqual(self.analyze_at(96, cut=97)["rules"][0]["verdict"], "INCOMPLETE")

    def test_cut_coverage_and_window_metadata(self):
        del self.rows[10:12]
        report = self.analyze_at(98, cut=97)
        evidence = report["rules"][2]["evidence"]
        self.assertEqual(evidence["expected"], 98)
        self.assertEqual(evidence["found"], 96)
        self.assertEqual(evidence["hourly_slots"], 96)
        self.assertEqual(evidence["coverage_pct"], round(96 / 98 * 100, 3))
        self.assertEqual(report["end"], self.at(168))
        self.assertEqual(report["window"], {
            "analysis_end": self.at(97), "cut": self.at(97), "shortened": True,
            "hours_covered": 97.0, "planned_hours": 168.0})

    def test_cut_ignores_later_snapshots_completions_smokes_and_deploys(self):
        self.change_after(98, "restart_count", 1)
        self.rows[97]["timers"][0]["last_exit_ts"] = self.at(98)
        self.smokes[-1]["conclusion"] = "failure"
        self.deploys = [{"databaseId": 44, "createdAt": self.at(98), "updatedAt": self.at(99)}]
        report = self.analyze_at(98, cut=97)
        self.assertEqual(report["overall"], "PASS")
        self.assertEqual(report["events"], [])
        self.assertEqual(report["information"]["deploy_runs"], [])
        self.assertEqual(report["rules"][2]["evidence"]["found"], 98)
        self.assertEqual(report["rules"][3]["evidence"]["successful_completions"], 5)
        self.assertEqual(report["rules"][3]["evidence"]["max_interval_hours"], 24)

    def test_cut_spotcheck_must_finish_by_cut(self):
        self.spot.update(started_at=self.at(72), finished_at=self.at(98))
        self.assertEqual(self.analyze_at(98, cut=97)["rules"][4]["verdict"], "FAIL")
        self.spot["finished_at"] = self.at(97)
        self.assertEqual(self.analyze_at(98, cut=97)["rules"][4]["verdict"], "PASS")
        self.spot.update(started_at=self.at(24), finished_at=self.at(25))
        self.assertEqual(self.analyze_at(98, cut=97)["rules"][4]["verdict"], "FAIL")

    def test_cut_invalid_boundaries_are_generic_input_errors(self):
        for hour in (23.999, 168.001):
            with self.subTest(hour=hour):
                stdout, stderr = io.StringIO(), io.StringIO()
                with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                    code = analyzer.main(self.arguments() + ["--cut", self.at(hour)])
                self.assertEqual(code, 2)
                self.assertEqual(stdout.getvalue(), "")
                self.assertEqual(stderr.getvalue(),
                                 "Input error: check file readability, JSON structure and UTC timestamps.\n")

    def test_cut_boundary_values_are_inclusive(self):
        for hour in (24, 168):
            with self.subTest(hour=hour):
                report = self.analyze_at(169, cut=hour)
                self.assertEqual(report["window"]["analysis_end"], self.at(hour))
                self.assertEqual(report["rules"][0]["evidence"]["required"], hour // 24)

    def test_markdown_window_and_shortened_notice(self):
        for cut in (None, 97):
            with self.subTest(cut=cut):
                report = self.analyze_at(169, cut=cut)
                output = analyzer.markdown(report)
                hours = 168.0 if cut is None else 97.0
                self.assertTrue(output.startswith(
                    f'Window: {self.at(0)} .. {self.at(hours)} ({hours} h of 168.0 h pre-registered)\n'))
                notice = "SHORTENED by --cut (owner decision): this is not the pre-registered 7-day result."
                self.assertEqual(notice in output, cut is not None)
                self.assertIn("\n\n| Rule | Verdict | Evidence |", output)

    def test_committed_burn_in_reproduction(self):
        data = Path(__file__).resolve().parents[2] / "docs" / "measurements" / "2026-12-17-burn-in"
        if not data.is_dir():
            self.skipTest("Committed burn-in evidence directory is absent")
        args = argparse.Namespace(
            log=str(data / "snapshots.jsonl"), start="2026-12-17T02:02:40Z",
            end="2026-12-24T02:02:40Z", cut="2026-12-21T03:02:40Z",
            smoke_runs=str(data / "smoke-runs.json"), deploy_runs=str(data / "deploy-runs.json"),
            spotcheck=str(data / "spotcheck.json"), projects="rpg-mmo-meta", planned=None,
            deploy_grace_min=20)
        now = analyzer.timestamp("2026-12-21T03:03:14Z")
        report = analyzer.analyze(args, now=now)
        self.assertEqual(report["overall"], "PASS", report["rules"])
        smoke, restarts, coverage, backup, spot = report["rules"]
        self.assertEqual(smoke["evidence"]["scheduled_runs"], 5)
        self.assertEqual(smoke["evidence"]["required"], 4)
        self.assertEqual(smoke["evidence"]["failed_or_unexecuted_run_ids"], [])
        self.assertEqual(smoke["evidence"]["in_progress_run_ids"], [])
        self.assertEqual(restarts["evidence"]["unplanned_events"], 0)
        self.assertEqual(restarts["evidence"]["planned_events"], 22)
        self.assertEqual(coverage["evidence"], {
            "expected": 98, "hourly_slots": 97, "found": 98, "coverage_pct": 98.98,
            "malformed_lines": 0, "gaps_over_2h": []})
        self.assertEqual(backup["evidence"]["successful_completions"], 4)
        self.assertEqual(round(backup["evidence"]["max_interval_hours"], 2), 24.04)
        self.assertEqual(spot["verdict"], "PASS")
        args.cut = None
        report = analyzer.analyze(args, now=now)
        self.assertEqual(report["overall"], "INCOMPLETE", report["rules"])
        self.assertEqual(report["rules"][3]["verdict"], "INCOMPLETE")


if __name__ == "__main__":
    unittest.main()
