package cmd

import "github.com/pelletier/go-toml"

func main() {
	config, err := toml.LoadFile("config.toml")
	if err != nil {
		panic(err)
	}

	println(config.Get("app.name").(string))
	println(config.Get("app.version").(string))
	println(config.Get("app.debug").(bool))
}
