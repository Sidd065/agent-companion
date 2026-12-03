package io.github.sidd065.agentcompanion.ui.manage

import io.github.sidd065.agentcompanion.core.HostHealth
import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.Locale

class HostHealthLineTest {
    @Test
    fun aLinuxHostShowsItsMemoryPressure() {
        Locale.setDefault(Locale.US)
        val h = HostHealth(memUsedPct = 50.04, memAvailableKiB = 8_000_000, psiSomeAvg10 = 0.12, loadAvg1 = 0.75)
        assertEquals("RAM 50.0% (7812 MiB free) · PSI 0.12% · Load 0.75", hostHealthLine(h))
    }

    @Test
    fun aMacHasNoPressureFigureAndIsNotShownOneOfZero() {
        Locale.setDefault(Locale.US)
        val h = HostHealth(memUsedPct = 51.2, memAvailableKiB = 3_584_000, psiUnavailable = true, loadAvg1 = 2.5)
        assertEquals("RAM 51.2% (3500 MiB free) · Load 2.50", hostHealthLine(h))
    }
}
