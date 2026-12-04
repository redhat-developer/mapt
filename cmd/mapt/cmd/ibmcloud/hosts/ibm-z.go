package hosts

import (
	"github.com/redhat-developer/mapt/cmd/mapt/cmd/params"
	"github.com/redhat-developer/mapt/pkg/integrations/github"
	"github.com/redhat-developer/mapt/pkg/integrations/gitlab"
	maptContext "github.com/redhat-developer/mapt/pkg/manager/context"
	ibmz "github.com/redhat-developer/mapt/pkg/provider/ibmcloud/action/ibm-z"
	"github.com/redhat-developer/mapt/pkg/provider/ibmcloud/modules/network"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

const (
	cmdIBMZ     = "ibm-z"
	cmdIBMZDesc = "manage ibm-z machines (s390x)"
)

func IBMZCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   cmdIBMZ,
		Short: cmdIBMZDesc,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := viper.BindPFlags(cmd.Flags()); err != nil {
				return err
			}
			return nil
		},
	}

	flagSet := pflag.NewFlagSet(cmdIBMZ, pflag.ExitOnError)
	params.AddCommonFlags(flagSet)
	c.PersistentFlags().AddFlagSet(flagSet)

	c.AddCommand(ibmZCreate(), ibmZDestroy())
	return c
}

func ibmZCreate() *cobra.Command {
	c := &cobra.Command{
		Use:   params.CreateCmdName,
		Short: params.CreateCmdName,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := viper.BindPFlags(cmd.Flags()); err != nil {
				return err
			}
			if err := network.ValidateNetworkMode(
				viper.GetString(params.VpcID),
				viper.GetString(params.SubnetID),
				viper.GetString(params.SubnetCIDR)); err != nil {
				return err
			}
			return ibmz.New(
				&maptContext.ContextArgs{
					Context:       cmd.Context(),
					ProjectName:   viper.GetString(params.ProjectName),
					BackedURL:     viper.GetString(params.BackedURL),
					ResultsOutput: viper.GetString(params.ConnectionDetailsOutput),
					Debug:         viper.IsSet(params.Debug),
					DebugLevel:    viper.GetUint(params.DebugLevel),
					GHRunnerArgs:  params.GithubRunnerArgs(&github.Linux, &github.S390x),
					GLRunnerArgs:  params.GitLabRunnerArgs(&gitlab.Linux, &gitlab.S390x),
					Tags:          viper.GetStringMapString(params.Tags),
				},
				&ibmz.ZArgs{
					VpcID:         viper.GetString(params.VpcID),
					SubnetID:      viper.GetString(params.SubnetID),
					SubnetCIDR:    viper.GetString(params.SubnetCIDR),
					Profile:       viper.GetString(params.IZProfile),
					DiskSize:      viper.GetInt(params.IZDiskSize),
					OtelAppCode:   viper.GetString(params.OtelAppCode),
					OtelAuthToken: viper.GetString(params.OtelAuthToken),
					OtelEndpoint:  viper.GetString(params.OtelEndpoint),
					OtelIndex:     viper.GetString(params.OtelIndex),
					OtelExtraAttrs: viper.GetStringMapString(params.OtelExtraAttrs),
				})
		},
	}
	flagSet := pflag.NewFlagSet(params.CreateCmdName, pflag.ExitOnError)
	flagSet.StringP(params.ConnectionDetailsOutput, "", "", params.ConnectionDetailsOutputDesc)
	flagSet.StringToStringP(params.Tags, "", nil, params.TagsDesc)
	flagSet.StringP(params.VpcID, "", "", params.VpcIDIbmCloudDesc)
	flagSet.StringP(params.SubnetID, "", "", params.SubnetIDIbmCloudDesc)
	flagSet.StringP(params.SubnetCIDR, "", "", params.SubnetCIDRDesc)
	flagSet.StringP(params.OtelAppCode, "", "", params.OtelAppCodeDesc)
	flagSet.StringP(params.OtelAuthToken, "", "", params.OtelAuthTokenDesc)
	flagSet.StringP(params.OtelEndpoint, "", "https://otel-input.corp.redhat.com", params.OtelEndpointDesc)
	flagSet.StringP(params.OtelIndex, "", "", params.OtelIndexDesc)
	flagSet.StringToStringP(params.OtelExtraAttrs, "", nil, params.OtelExtraAttrsDesc)
	flagSet.String(params.IZProfile, params.IZProfileDefault, params.IZProfileDesc)
	flagSet.Int(params.IZDiskSize, params.IZDiskSizeDefault, params.IZDiskSizeDesc)
	params.AddGHActionsFlags(flagSet)
	params.AddGitLabRunnerFlags(flagSet)
	flagSet.Int(params.GlRunnerConcurrent, params.GlRunnerConcurrentS390xDefault, params.GlRunnerConcurrentDesc)
	c.PersistentFlags().AddFlagSet(flagSet)
	return c
}

func ibmZDestroy() *cobra.Command {
	c := &cobra.Command{
		Use:   params.DestroyCmdName,
		Short: params.DestroyCmdName,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := viper.BindPFlags(cmd.Flags()); err != nil {
				return err
			}
			return ibmz.Destroy(&maptContext.ContextArgs{
				Context:      cmd.Context(),
				ProjectName:  viper.GetString(params.ProjectName),
				BackedURL:    viper.GetString(params.BackedURL),
				Debug:        viper.IsSet(params.Debug),
				DebugLevel:   viper.GetUint(params.DebugLevel),
				Serverless:   viper.IsSet(params.Serverless),
				ForceDestroy: viper.IsSet(params.ForceDestroy),
				KeepState:    viper.IsSet(params.KeepState),
				GHRunnerArgs: params.GithubRunnerDeregisterArgs(&github.S390x),
			})
		},
	}
	flagSet := pflag.NewFlagSet(params.DestroyCmdName, pflag.ExitOnError)
	flagSet.Bool(params.Serverless, false, params.ServerlessDesc)
	flagSet.Bool(params.ForceDestroy, false, params.ForceDestroyDesc)
	flagSet.Bool(params.KeepState, false, params.KeepStateDesc)
	params.AddGHActionsFlags(flagSet)
	c.PersistentFlags().AddFlagSet(flagSet)
	return c
}
