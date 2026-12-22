package rt

import "os"

// Natives of Std.Debug (std/Std/Debug.kelp).

func N_Std_Debug__log(text string) struct{} {
	if at := kelpLocation(); at != "" {
		text = at + ": " + text
	}
	os.Stderr.WriteString(text + "\n")
	return struct{}{}
}
