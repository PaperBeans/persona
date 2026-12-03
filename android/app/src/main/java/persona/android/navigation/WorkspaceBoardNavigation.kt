package persona.android.navigation

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.Serializable

/** Sidebar route for the hub-wide Workspace Board (`GET`/`POST /api/v1/workspace-board`). */
@Serializable
internal data object WorkspaceBoardRoute : NavKey
