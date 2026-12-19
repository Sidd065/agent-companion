package io.github.sidd065.agentcompanion.ui.manage

import io.github.sidd065.agentcompanion.core.ScheduledTask
import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.Locale
import java.util.TimeZone

class ScheduleWhenTest {
    private val utc = TimeZone.getTimeZone("UTC")
    private val now = 1_780_272_000_000L // 1 Jun 2026, 00:00 UTC

    private fun whenOf(t: ScheduledTask) = scheduleWhen(t, now = now, zone = utc, locale = Locale.US)

    @Test fun aTaskThatRunsOnceSaysWhen() {
        assertEquals("once at 21 Dec, 14:30", whenOf(ScheduledTask(kind = "once", runAt = 1_797_863_400_000L)))
        assertEquals("once at 2 Mar 2027, 09:05", whenOf(ScheduledTask(kind = "once", runAt = 1_803_978_300_000L)))
        assertEquals("once", whenOf(ScheduledTask(kind = "once")))
    }

    @Test fun repeatingTasksKeepTheirCronLineOrInterval() {
        assertEquals("0 9 * * 1-5", whenOf(ScheduledTask(kind = "cron", cron = "0 9 * * 1-5")))
        assertEquals("every 300s", whenOf(ScheduledTask(kind = "interval", intervalSec = 300)))
    }
}
