package httpapi

import (
	"os"

	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
)

func createRecoveryFile(dir string) (*os.File, error) {
	return sysres.CreateRecoveryFile(dir)
}

func publishRecoveryFile(source, destination string) error {
	return sysres.PublishRecoveryFile(source, destination)
}

func createProfileRecoveryDir(dir string) (string, error) {
	return sysres.CreateProfileRecoveryDir(dir)
}

func publishRecoveryDirectory(source, destination string) error {
	return sysres.PublishRecoveryDirectory(source, destination)
}
