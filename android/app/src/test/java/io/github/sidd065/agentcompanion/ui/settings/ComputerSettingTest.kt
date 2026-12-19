package io.github.sidd065.agentcompanion.ui.settings

import org.junit.Assert.assertEquals
import org.junit.Test

class ComputerSettingTest {
    @Test fun showsWhatTheConnectedComputersHave() {
        assertEquals(ComputerSetting(on = true, enabled = true, note = null), computerSetting(listOf("Laptop" to true, "Desktop" to true)))
        assertEquals(ComputerSetting(on = false, enabled = true, note = null), computerSetting(listOf("Laptop" to false)))
        // When they differ the switch is off (turning it on turns it on for all) and says where it is on.
        assertEquals(
            ComputerSetting(on = false, enabled = true, note = "On for Laptop only."),
            computerSetting(listOf("Laptop" to true, "Desktop" to false)),
        )
        // A computer whose answer hasn't come yet doesn't count.
        assertEquals(ComputerSetting(on = true, enabled = true, note = null), computerSetting(listOf("Laptop" to true, "Desktop" to null)))
    }

    @Test fun cannotBeChangedWithoutAComputer() {
        assertEquals(ComputerSetting(on = false, enabled = false, note = "Connect to a computer to change this."), computerSetting(emptyList()))
        assertEquals(ComputerSetting(on = false, enabled = false, note = null), computerSetting(listOf("Laptop" to null)))
    }
}
