package hosts

const (
	airgap     string = "airgap"
	airgapDesc string = "if this flag is set the host will be created as airgap machine. Access will done through a bastion"

	paramUsername     string = "username"
	paramUsernameDesc string = "username for general user. SSH accessible with generated private key"
	defaultUsername   string = "ec2-user"
)
