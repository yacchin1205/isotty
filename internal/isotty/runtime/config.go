package runtimecfg

import "errors"

type RuntimeConfig struct {
	AptPackages []string
	// NodeVersion and PythonVersion are "" when npm and pip are not enabled.
	NodeVersion   string
	NpmPackages   []string
	PythonVersion string
	PipPackages   []string
	Containers    []string
	Agents        []string
}

func Load(projectPath string) (RuntimeConfig, error) {
	var cfg RuntimeConfig
	var err error
	if cfg.AptPackages, err = AptList.Load(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.NodeVersion, err = NodeVersion(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.NpmPackages, err = NpmList.Load(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.PythonVersion, err = PythonVersion(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.PipPackages, err = PipList.Load(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.Containers, err = ContainerList.Load(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if cfg.Agents, err = ListAgents(projectPath); err != nil {
		return RuntimeConfig{}, err
	}
	if len(cfg.NpmPackages) > 0 && cfg.NodeVersion == "" {
		return RuntimeConfig{}, errors.New(NpmList.Path(projectPath) + " lists packages, but npm is not enabled; run `isotty runtime npm enable --node <major>`")
	}
	if len(cfg.PipPackages) > 0 && cfg.PythonVersion == "" {
		return RuntimeConfig{}, errors.New(PipList.Path(projectPath) + " lists requirements, but pip is not enabled; run `isotty runtime pip enable --python <version>`")
	}
	return cfg, nil
}
