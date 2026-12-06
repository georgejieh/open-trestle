import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

@RestController
@RequestMapping("/api/users")
public class UserController {
    @GetMapping("/{id}")
    public String get(@PathVariable long id) {
        return "user";
    }

    @PostMapping(value = "/batch")
    public void create() {}

    @GetMapping({"/active", "/enabled"})
    public void active() {}

    @PostMapping
    public void save() {}

    @GetMapping(path = BASE + "/search")
    public void search() {}

    @Override
    public String toString() {
        return "UserController";
    }
}
