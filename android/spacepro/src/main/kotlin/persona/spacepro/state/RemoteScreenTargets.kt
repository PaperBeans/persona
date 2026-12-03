package persona.spacepro.state

import persona.spacepro.remote.RfbProtocol

/** Connection details a Remote Screen window needs, recorded once when the workspace connects (live or demo). */
data class RemoteScreenCredentials(
    val hubUrl: String? = null,
    val bearerToken: String? = null,
    val hubFingerprint: String? = null,
    val systemTrusted: Boolean = false,
    val demoMode: Boolean = false,
)

/**
 * Derives a Remote Screen target from the machine list instead of relying only on the map that
 * [SpatialAppController.openRemoteScreenWindow] fills. A window opened by a cold-start deep link (before the hub
 * reconnect delivers machines) or kept open across a reconnect (which rebuilds the state) recovers its target as soon
 * as the machine appears, and never switches to a different machine.
 */
object RemoteScreenTargets {
    /** An explicitly opened target wins; otherwise the target is hydrated from [SpatialUiState.machines]. */
    fun resolve(state: SpatialUiState, machineId: String): RemoteScreenTarget? {
        state.remoteScreenTargets[machineId]?.let { return it }
        val credentials = state.remoteScreenCredentials ?: return null
        val machine = state.machines.firstOrNull { it.id == machineId } ?: return null
        return RemoteScreenTarget(
            machineId = machine.id,
            machineName = machine.displayName,
            hubUrl = credentials.hubUrl,
            bearerToken = credentials.bearerToken,
            hubFingerprint = credentials.hubFingerprint,
            systemTrusted = credentials.systemTrusted,
            demoMode = credentials.demoMode,
            viewOnly = true,
        )
    }

    /** Target for a window opened without a bound machine id: the active one, then any explicit one. */
    fun resolveUnbound(state: SpatialUiState): RemoteScreenTarget? =
        state.activeRemoteScreenMachineId?.let { resolve(state, it) }
            ?: state.remoteScreenTargets.values.firstOrNull()

    /** A hub without a pinned fingerprint, or reached on an origin the system trusts, needs no SPKI preflight. */
    fun systemTrusted(fingerprint: String?, liveUrl: String?, systemOrigins: Set<String>): Boolean =
        fingerprint == null || (liveUrl?.let(RfbProtocol::originKey)?.let { it in systemOrigins } == true)

    fun credentialsFor(
        hubUrl: String?,
        token: String?,
        fingerprint: String?,
        systemOrigins: Set<String>,
    ): RemoteScreenCredentials = RemoteScreenCredentials(
        hubUrl = hubUrl,
        bearerToken = token,
        hubFingerprint = fingerprint,
        systemTrusted = systemTrusted(fingerprint, hubUrl, systemOrigins),
        demoMode = false,
    )

    val demoCredentials: RemoteScreenCredentials = RemoteScreenCredentials(demoMode = true)
}
